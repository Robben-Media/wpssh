package cmd

import (
	"os"
	"testing"
)

// TestUndeliveredOutputIsAnError checks that a command whose output the output
// device refuses fails, in each way a command prints.
func TestUndeliveredOutputIsAnError(t *testing.T) {
	const rows = `[{"hook":"demo_hook","next_run_relative":"1 hour","recurrence":"1 day"}]`
	sshSiteReplying(t, "standard", func(string) (string, uint32) { return rows, 0 })
	for name, argv := range map[string][]string{
		"table":       {"--site=site", "cron", "event", "list"},
		"plain":       {"--site=site", "--plain", "cron", "event", "list"},
		"json":        {"--site=site", "--json", "cron", "event", "list"},
		"passthrough": {"--site=site", "option", "get", "blogname"},
		"registry":    {"sites", "list"},
		"version":     {"--plain", "version"},
	} {
		t.Run(name, func(t *testing.T) {
			full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
			if err != nil {
				t.Skip("no /dev/full on this system")
			}
			defer full.Close()
			if err := runCLITo(t, full, argv...); err == nil {
				t.Error("the command reported success")
			}
			// The failure belongs to that run only.
			if _, _, err := runCLI(t, argv...); err != nil {
				t.Errorf("with a working output: %v", err)
			}
		})
	}
}
