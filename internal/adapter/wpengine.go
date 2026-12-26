package adapter

import (
	"context"
	"io"
	"time"

	"github.com/builtbyrobben/wpssh/internal/registry"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
)

// WPEngineAdapter handles WP Engine's ephemeral SSH environment.
//
// Key differences from standard:
//   - Ephemeral sessions with a 10-minute timeout
//   - No SCP support
//   - WordPress path is ~/sites/{install_name}/
//   - Upload destination: ~/sites/{install_name}/_wpeprivate/
type WPEngineAdapter struct{}

var _ Adapter = (*WPEngineAdapter)(nil)

func (a *WPEngineAdapter) Name() string { return "wpengine" }

// Exec runs a pre-built remote shell command on WP Engine.
// Callers (via wpcli.Command.Build) already include the cd + wp prefix.
// WP Engine's SSH environment places sites at ~/sites/{user}/ when configured.
func (a *WPEngineAdapter) Exec(ctx context.Context, client *internalssh.SSHClient, site *registry.Site, wpCmd string) (internalssh.ExecResult, error) {
	execCtx, cancel := sessionContext(ctx, site)
	defer cancel()
	return client.Exec(execCtx, wpengineClientConfig(site), site.CanonicalHost, wpCmd)
}

// ExecStream runs a pre-built remote shell command on WP Engine and streams
// its stdout, within the same session timeout as Exec.
func (a *WPEngineAdapter) ExecStream(ctx context.Context, client *internalssh.SSHClient, site *registry.Site, wpCmd string, stdout io.Writer) (internalssh.ExecResult, error) {
	execCtx, cancel := sessionContext(ctx, site)
	defer cancel()
	return client.ExecStream(execCtx, wpengineClientConfig(site), site.CanonicalHost, wpCmd, stdout)
}

// ExecStdin runs a pre-built remote shell command on WP Engine with stdin
// streamed to it, within the same session timeout as Exec.
func (a *WPEngineAdapter) ExecStdin(ctx context.Context, client *internalssh.SSHClient, site *registry.Site, wpCmd string, stdin io.Reader) (internalssh.ExecResult, error) {
	execCtx, cancel := sessionContext(ctx, site)
	defer cancel()
	return client.ExecWithStdin(execCtx, wpengineClientConfig(site), site.CanonicalHost, wpCmd, stdin)
}

// sessionContext enforces WP Engine's 10-minute session timeout for a site
// behind its gateway, also when the site's saved host type is "standard".
func sessionContext(ctx context.Context, site *registry.Site) (context.Context, context.CancelFunc) {
	if !BehindGateway(site) {
		return ctx, func() {}
	}
	timeout := 10 * time.Minute
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	return context.WithTimeout(ctx, timeout)
}

func wpengineClientConfig(site *registry.Site) internalssh.ClientConfig {
	return internalssh.ClientConfig{
		Host:           site.Hostname,
		Port:           site.Port,
		User:           site.User,
		IdentityFile:   site.IdentityFile,
		ConnectTimeout: 30 * time.Second,
	}
}
