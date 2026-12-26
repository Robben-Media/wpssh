package cmd

import (
	"testing"

	"github.com/alecthomas/kong"
)

// runCLI runs argv as the wpgo command line does and returns what it wrote to
// stdout and stderr, and the error that makes it exit non-zero.
func runCLI(t *testing.T, argv ...string) (stdout, stderr string, err error) {
	t.Helper()
	stderr, err = captureStderr(t, func() error {
		var runErr error
		stdout, runErr = stdoutOf(t, func() error {
			var cli CLI
			parser, err := kong.New(&cli, append(slotOptions, kong.DefaultEnvars("WPGO"))...)
			if err != nil {
				return err
			}
			ctx, err := parser.Parse(argv)
			if err != nil {
				return err
			}
			return ctx.Run(&cli.Globals)
		})
		return runErr
	})
	return stdout, stderr, err
}
