package cmd

import (
	"strings"
	"testing"
)

// TestGetPreviewShowsTheCommand checks that a preview of the get commands that
// parse the site's answer succeeds, although it has no answer to parse.
func TestGetPreviewShowsTheCommand(t *testing.T) {
	for _, argv := range [][]string{
		{"plugin", "get", "demo"},
		{"theme", "get", "demo"},
		{"post", "get", "7"},
		{"user", "get", "demo"},
	} {
		t.Run(argv[0], func(t *testing.T) {
			fakeSite(t, "standard")
			out, preview, err := runCLI(t, append([]string{"-s", "site", "--dry-run"}, argv...)...)
			if err != nil || out != "" || !strings.Contains(preview, "wp "+argv[0]+" get") {
				t.Errorf("stdout = %q, stderr = %q, %v; want only the command", out, preview, err)
			}
		})
	}
}
