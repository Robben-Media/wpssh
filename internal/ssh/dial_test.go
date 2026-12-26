package ssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// serveAgent starts an SSH agent that holds only key and points
// SSH_AUTH_SOCK at it.
func serveAgent(t *testing.T, key ed25519.PrivateKey) {
	t.Helper()
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	serveKeyring(t, keyring)
}

// serveKeyring starts an SSH agent that answers from keyring and points
// SSH_AUTH_SOCK at it.
func serveKeyring(t *testing.T, keyring agent.Agent) {
	t.Helper()
	dir, err := os.MkdirTemp("", "agent") // t.TempDir can exceed the socket path limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = agent.ServeAgent(keyring, conn)
			}()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", sock)
}

// TestDialLogsInWithAnAgentKey checks that a host with no usable identity file
// accepts a login signed by the running agent, and that the connection then
// outlives the connect timeout.
func TestDialLogsInWithAnAgentKey(t *testing.T) {
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	_, agentKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	agentSigner, err := ssh.NewSignerFromKey(agentKey)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(key.Marshal(), agentSigner.PublicKey().Marshal()) {
			return nil, errors.New("unknown key")
		}
		return &ssh.Permissions{}, nil
	}}
	serverCfg.AddHostKey(hostSigner)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		sshConn, _, reqs, err := ssh.NewServerConn(conn, serverCfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		_ = sshConn.Wait()
	}()
	serveAgent(t, agentKey)

	const connectTimeout = time.Second
	client, err := dial(context.Background(), ClientConfig{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, User: "u", ConnectTimeout: connectTimeout,
	}, false)
	if err != nil {
		t.Fatalf("login with the agent's key: %v", err)
	}
	defer client.Close()

	time.Sleep(connectTimeout + 50*time.Millisecond)
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		t.Errorf("the connect timeout ended a connection that was already up: %v", err)
	}
}

// TestDialGivesUpOnASilentServer checks that a server that accepts the
// connection and then says nothing holds dial no longer than the caller's
// deadline, or the connect timeout when the caller set no deadline.
func TestDialGivesUpOnASilentServer(t *testing.T) {
	const limit = 100 * time.Millisecond
	for _, tc := range []struct {
		name           string
		ctxTimeout     time.Duration
		connectTimeout time.Duration
		want           error
	}{
		{"caller deadline", limit, time.Minute, context.DeadlineExceeded},
		{"connect timeout", time.Minute, limit, os.ErrDeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close() // Never accepted: the kernel completes the TCP connection.
			_, key, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			serveAgent(t, key)
			ctx, cancel := context.WithTimeout(context.Background(), tc.ctxTimeout)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				_, err := dial(ctx, ClientConfig{
					Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, User: "u", ConnectTimeout: tc.connectTimeout,
				}, false)
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, tc.want) {
					t.Errorf("dial = %v, want %v", err, tc.want)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("dial still waits for the server, long after its limit of %s", limit)
			}
		})
	}
}

// silentKeyring is an agent that never signs, and never lists its keys either
// when silentList is set, like one that waits for someone to confirm.
type silentKeyring struct {
	agent.Agent
	silentList bool
	done       chan struct{}
}

func (k silentKeyring) List() ([]*agent.Key, error) {
	if k.silentList {
		<-k.done
	}
	return k.Agent.List()
}

func (k silentKeyring) Sign(ssh.PublicKey, []byte) (*ssh.Signature, error) {
	<-k.done
	return nil, errors.New("never signed")
}

// TestDialGivesUpOnASilentAgent checks that an agent that does not answer
// holds dial no longer than the caller's deadline or the connect timeout.
func TestDialGivesUpOnASilentAgent(t *testing.T) {
	const limit = 100 * time.Millisecond
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return &ssh.Permissions{}, nil
	}}
	serverCfg.AddHostKey(signer)
	for _, tc := range []struct {
		name                       string
		silentList                 bool
		ctxTimeout, connectTimeout time.Duration
	}{
		{"listing, caller deadline", true, limit, time.Minute},
		{"listing, connect timeout", true, time.Minute, limit},
		{"signing, caller deadline", false, limit, time.Minute},
		{"signing, connect timeout", false, time.Minute, limit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				if conn, err := listener.Accept(); err == nil {
					defer conn.Close()
					_, _, _, _ = ssh.NewServerConn(conn, serverCfg)
				}
			}()
			keyring := silentKeyring{Agent: agent.NewKeyring(), silentList: tc.silentList, done: make(chan struct{})}
			defer close(keyring.done)
			if err := keyring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
				t.Fatal(err)
			}
			serveKeyring(t, keyring)
			ctx, cancel := context.WithTimeout(context.Background(), tc.ctxTimeout)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				_, err := dial(ctx, ClientConfig{
					Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, User: "u", ConnectTimeout: tc.connectTimeout,
				}, false)
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Error("logged in without an answer from the agent")
				}
			case <-time.After(2 * time.Second):
				t.Errorf("dial still waits for the agent, long after its limit of %s", limit)
			}
		})
	}
}

// TestDialReachesAnIPv6Address checks that an address with colons of its own
// is dialed.
func TestDialReachesAnIPv6Address(t *testing.T) {
	listener, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	defer listener.Close()
	reached := make(chan struct{})
	go func() {
		if conn, err := listener.Accept(); err == nil {
			close(reached)
			conn.Close()
		}
	}()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serveAgent(t, key)

	_, err = dial(context.Background(), ClientConfig{
		Host: "::1", Port: listener.Addr().(*net.TCPAddr).Port, User: "u", ConnectTimeout: time.Second,
	}, false)
	select {
	case <-reached: // It hangs up, so dial fails after connecting.
	case <-time.After(time.Second):
		t.Errorf("never connected: %v", err)
	}
}
