package cmd

import (
	"strings"
	"testing"
)

// checkCase is a command that asks a site a yes-or-no question, and the
// sentences it answers with.
type checkCase struct {
	argv    []string
	yes, no string
}

var checkCases = []checkCase{
	{[]string{"core", "is-installed"}, "WordPress is installed.", "WordPress is not installed."},
	{[]string{"plugin", "is-active", "demo"}, "Plugin demo is active.", "Plugin demo is not active."},
	{[]string{"plugin", "is-installed", "demo"}, "Plugin demo is installed.", "Plugin demo is not installed."},
	{[]string{"theme", "is-active", "demo"}, "Theme demo is active.", "Theme demo is not active."},
	{[]string{"theme", "is-installed", "demo"}, "Theme demo is installed.", "Theme demo is not installed."},
	{[]string{"post", "exists", "7"}, "Post 7 exists.", "Post 7 does not exist."},
	{[]string{"user", "exists", "demo"}, "User demo exists.", "User demo does not exist."},
	{[]string{"role", "exists", "demo"}, "Role demo exists.", "Role demo does not exist."},
	{[]string{"config", "has", "DEMO"}, "Config constant DEMO is defined.", "Config constant DEMO is not defined."},
}

func (c checkCase) name() string { return c.argv[0] + " " + c.argv[1] }

// on returns the command line that asks c of the test site.
func (c checkCase) on(flags ...string) []string {
	return append(append(flags, "-s", "site"), c.argv...)
}

// TestChecksAnswerInASentence checks how every check reads for both answers.
func TestChecksAnswerInASentence(t *testing.T) {
	for _, tc := range checkCases {
		t.Run(tc.name(), func(t *testing.T) {
			var status uint32
			sshSiteReplying(t, "standard", func(string) (string, uint32) { return "", status })
			for answer, want := range map[uint32]string{0: tc.yes, 1: tc.no} {
				status = answer
				if out, _, err := runCLI(t, tc.on()...); err != nil || out != want+"\n" {
					t.Errorf("exit %d: %q, %v; want %q", answer, out, err, want)
				}
			}
		})
	}
}

// TestDryRunChecksGiveNoAnswer checks that a preview, which asks the site
// nothing, shows the command and claims no answer.
func TestDryRunChecksGiveNoAnswer(t *testing.T) {
	for _, tc := range checkCases {
		t.Run(tc.name(), func(t *testing.T) {
			fakeSite(t, "standard")
			out, preview, err := runCLI(t, tc.on("--dry-run")...)
			if err != nil || out != "" || !strings.Contains(preview, "[dry-run]") {
				t.Errorf("stdout = %q, stderr = %q, %v; want only a preview", out, preview, err)
			}
		})
	}
}
