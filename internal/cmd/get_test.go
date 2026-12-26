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

// TestOptionGetAsksForTheFormat checks that wp is asked for JSON only when the
// caller wants it, and that its answer is passed on.
func TestOptionGetAsksForTheFormat(t *testing.T) {
	execs := sshSiteReplying(t, "standard", func(command string) (string, uint32) {
		if strings.Contains(command, "--format='json'") {
			return "\"demo\"\n", 0
		}
		return "demo\n", 0
	})
	for _, tc := range []struct {
		flags []string
		want  string
	}{{[]string{"--json"}, "\"demo\"\n"}, {nil, "demo\n"}} {
		out, _, err := runCLI(t, append(append([]string{"-s", "site"}, tc.flags...), "option", "get", "blogname")...)
		if err != nil || out != tc.want {
			t.Errorf("%v: %q, %v; want %q (sent %q)", tc.flags, out, err, tc.want, execs())
		}
	}
}
