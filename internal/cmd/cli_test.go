package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
			return runArgv(argv)
		})
		return runErr
	})
	return stdout, stderr, err
}

// runArgv runs argv as wpgo does.
func runArgv(argv []string) error {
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
}

// runCLITo runs argv as wpgo with stdout as its standard output.
func runCLITo(t *testing.T, stdout *os.File, argv ...string) error {
	t.Helper()
	saved := os.Stdout
	os.Stdout = stdout
	defer func() { os.Stdout = saved }()
	_, err := captureStderr(t, func() error { return runArgv(argv) })
	return err
}

func configPath() string {
	return filepath.Join(os.Getenv("HOME"), ".config", "wpgo", "config.json")
}

// setConfig sets one key of the config.json that wpgo reads.
func setConfig(t *testing.T, key string, value any) {
	t.Helper()
	cfg := map[string]any{}
	if b, err := os.ReadFile(configPath()); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			t.Fatal(err)
		}
	}
	cfg[key] = value
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSavedFormatIsTheDefault checks that the output format saved by setup
// applies to commands on a site and on the registry, and that a format flag
// still wins.
func TestSavedFormatIsTheDefault(t *testing.T) {
	const rows = `[{"hook":"demo_hook","next_run_relative":"1 hour","recurrence":"1 day"}]`
	sshSiteReplying(t, "standard", func(string) (string, uint32) { return rows, 0 })
	for _, tc := range []struct {
		name, format string
		flags        []string
		want         string // first bytes of the event list
		wantSites    string // first bytes of the site list
	}{
		{"json", "json", nil, "[\n", "[\n"},
		{"plain", "plain", nil, "demo_hook\t", "ALIAS"},
		{"table", "table", nil, "HOOK", "ALIAS"},
		{"json, --plain given", "json", []string{"--plain"}, "demo_hook\t", "ALIAS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setConfig(t, "default_format", tc.format)
			out, _, err := runCLI(t, append(tc.flags, "-s", "site", "cron", "event", "list")...)
			if err != nil || !strings.HasPrefix(out, tc.want) {
				t.Errorf("cron event list = %q, %v; want it to start with %q", out, err, tc.want)
			}
			out, _, err = runCLI(t, append(tc.flags, "sites", "list")...)
			if err != nil || !strings.HasPrefix(out, tc.wantSites) {
				t.Errorf("sites list = %q, %v; want it to start with %q", out, err, tc.wantSites)
			}
		})
	}
}

// TestBrokenConfigStillAllowsHelp checks that commands that need no config
// work when the file cannot be read, and that the others report it.
func TestBrokenConfigStillAllowsHelp(t *testing.T) {
	fakeSite(t, "standard")
	if err := os.WriteFile(configPath(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "version"); err != nil {
		t.Errorf("version: %v", err)
	}
	if _, _, err := runCLI(t, "sites", "list"); err == nil {
		t.Error("sites list ignored a broken config")
	}
}
