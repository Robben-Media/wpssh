package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/builtbyrobben/wpssh/internal/mcpserver"
)

var version = "dev"

var (
	errTokenLength = errors.New("WPSMCP_TOKEN must contain at least 32 characters")
	errTLSConfig   = errors.New("WPSMCP_TLS_CERT_FILE and WPSMCP_TLS_KEY_FILE must be set together")
	errPublicHTTP  = errors.New("non-loopback listener requires TLS certificate and key")
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if err := run(); err != nil {
		slog.Error("wpssh MCP stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	token, err := loadToken()
	if err != nil {
		return err
	}
	if len(token) < 32 {
		return errTokenLength
	}
	addr := os.Getenv("WPSMCP_LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	cert, key := os.Getenv("WPSMCP_TLS_CERT_FILE"), os.Getenv("WPSMCP_TLS_KEY_FILE")
	if (cert == "") != (key == "") {
		return errTLSConfig
	}
	if cert == "" && !loopbackAddress(addr) && os.Getenv("WPSMCP_BEHIND_PROXY") != "1" {
		return errPublicHTTP
	}
	service, err := mcpserver.NewService()
	if err != nil {
		return fmt.Errorf("initialize WordPress service: %w", err)
	}
	defer service.Close()

	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpserver.BearerAuth(token, mcpserver.Handler(service, os.Getenv("WPSMCP_ALLOW_WRITES") == "1", version)))
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	slog.Info("wpssh MCP listening", "address", addr)
	return serve(ctx, server, 15*time.Second, func() error {
		if cert != "" {
			return server.ListenAndServeTLS(cert, key)
		}
		return server.ListenAndServe()
	})
}

// serve runs listen until it fails or ctx ends, and then gives open requests
// up to drain to finish. It returns an error when they did not.
func serve(ctx context.Context, server *http.Server, drain time.Duration, listen func() error) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	shutdown := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drain)
		defer cancel()
		shutdown <- server.Shutdown(shutdownCtx)
	}()
	err := listen()
	if errors.Is(err, http.ErrServerClosed) {
		if err := <-shutdown; err != nil {
			return fmt.Errorf("shut down with requests still open: %w", err)
		}
		return nil
	}
	stop()
	<-shutdown
	return fmt.Errorf("serve MCP: %w", err)
}

func loadToken() (string, error) {
	if path := os.Getenv("WPSMCP_TOKEN_FILE"); path != "" {
		data, err := os.ReadFile(path) // #nosec G304 -- the operator supplies the secret file path.
		if err != nil {
			return "", fmt.Errorf("read WPSMCP_TOKEN_FILE: %w", err)
		}
		return string(bytes.TrimSpace(data)), nil
	}
	return strings.TrimSpace(os.Getenv("WPSMCP_TOKEN")), nil
}

func loopbackAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}
