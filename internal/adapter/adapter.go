package adapter

import (
	"context"
	"io"

	"github.com/builtbyrobben/wpssh/internal/registry"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
)

// Adapter defines how commands are executed on a host.
// Different hosting environments (cPanel, WP Engine) implement this interface.
type Adapter interface {
	// Exec runs a wp-cli command on the remote site.
	// The wpCmd should be the wp-cli arguments (e.g., "plugin list --format=json").
	Exec(ctx context.Context, client *internalssh.SSHClient, site *registry.Site, wpCmd string) (internalssh.ExecResult, error)

	// ExecStream runs a wp-cli command like Exec but copies its stdout to
	// stdout as it arrives; the returned ExecResult has an empty Stdout.
	ExecStream(ctx context.Context, client *internalssh.SSHClient, site *registry.Site, wpCmd string, stdout io.Writer) (internalssh.ExecResult, error)

	// ExecStdin runs a wp-cli command like Exec with stdin copied to the
	// command's stdin; the command sees EOF when stdin returns io.EOF or an
	// error.
	ExecStdin(ctx context.Context, client *internalssh.SSHClient, site *registry.Site, wpCmd string, stdin io.Reader) (internalssh.ExecResult, error)

	// Name returns the adapter identifier (e.g., "standard", "wpengine").
	Name() string
}
