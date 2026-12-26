package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WPSMCP_TOKEN", "environment-secret")
	t.Setenv("WPSMCP_TOKEN_FILE", path)
	token, err := loadToken()
	if err != nil || token != "file-secret" {
		t.Fatalf("loadToken() = %q, %v", token, err)
	}
}

func TestLoopbackAddress(t *testing.T) {
	for _, tc := range []struct {
		address string
		want    bool
	}{
		{"127.0.0.1:8080", true},
		{"[::1]:8080", true},
		{"0.0.0.0:8080", false},
		{"192.0.2.1:8080", false},
		{"localhost:8080", false},
		{"invalid", false},
	} {
		if got := loopbackAddress(tc.address); got != tc.want {
			t.Errorf("loopbackAddress(%q) = %v, want %v", tc.address, got, tc.want)
		}
	}
}

func TestRunRejectsPublicPlainHTTP(t *testing.T) {
	t.Setenv("WPSMCP_TOKEN", "12345678901234567890123456789012")
	t.Setenv("WPSMCP_LISTEN_ADDR", "0.0.0.0:8080")
	t.Setenv("WPSMCP_TLS_CERT_FILE", "")
	t.Setenv("WPSMCP_TLS_KEY_FILE", "")
	t.Setenv("WPSMCP_BEHIND_PROXY", "")
	if err := run(); !errors.Is(err, errPublicHTTP) {
		t.Fatalf("run() = %v, want public HTTP rejection", err)
	}
}

// TestServeReportsRequestsCutOffAtShutdown checks that stopping the server is
// a clean exit only when every open request could finish.
func TestServeReportsRequestsCutOffAtShutdown(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drain   time.Duration
		wantErr error
	}{
		{"request finishes in time", time.Minute, nil},
		{"request outlasts the wait", 20 * time.Millisecond, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			started, finish := make(chan struct{}), make(chan struct{})
			server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				close(started)
				<-finish
			})}
			ctx, terminate := context.WithCancel(context.Background())
			defer terminate()
			served := make(chan error, 1)
			go func() {
				served <- serve(ctx, server, tc.drain, func() error { return server.Serve(listener) })
			}()
			go func() {
				if resp, err := http.Get("http://" + listener.Addr().String()); err == nil {
					resp.Body.Close()
				}
			}()
			<-started
			terminate()
			if tc.wantErr == nil {
				close(finish)
			} else {
				defer close(finish)
			}
			if err := <-served; !errors.Is(err, tc.wantErr) {
				t.Errorf("serve = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
