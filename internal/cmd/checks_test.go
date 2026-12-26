package cmd

import (
	"encoding/json"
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

// TestChecksReportFailuresAsErrors checks that a command which could not
// answer is an error, and that exit status 1 with harmless output is still
// "no". wp-cli also exits 1 for most errors and prints them after "Error:".
func TestChecksReportFailuresAsErrors(t *testing.T) {
	// wp-cli colors the label of an error when its config asks for color.
	inColor := func(stderr string) string {
		return strings.ReplaceAll(stderr, "Error:", "\x1b[31;1mError:\x1b[0m")
	}
	failures := map[string]remoteAnswer{
		"wp missing":         {stderr: "bash: line 1: wp: command not found\n", status: 127},
		"PHP crash":          {stderr: "PHP Fatal error:  Allowed memory size exhausted\n", status: 255},
		"database down":      {stderr: "Error: Error establishing a database connection.\n", status: 1},
		"the same in color":  {stderr: inColor("Error: Error establishing a database connection.\n"), status: 1},
		"path missing, bash": {stderr: "bash: line 1: cd: /srv/none: No such file or directory\n", status: 1},
		"path missing, zsh":  {stderr: "zsh:cd:1: no such file or directory: /srv/none\n", status: 1},
	}
	warning := remoteAnswer{stderr: "PHP Deprecated:  Something old in /srv/demo.php on line 3\n", status: 1}

	for _, tc := range checkCases {
		t.Run(tc.name(), func(t *testing.T) {
			var answer remoteAnswer
			sshSiteAnswering(t, "standard", func(string) remoteAnswer { return answer })
			for name, failure := range failures {
				answer = failure
				if out, _, err := runCLI(t, tc.on()...); err == nil || out != "" {
					t.Errorf("%s: printed %q, %v; want only an error", name, out, err)
				} else if !strings.Contains(err.Error(), strings.TrimSpace(failure.stderr)) {
					t.Errorf("%s: err = %q, want the remote message", name, err)
				}
			}
			answer = warning
			if out, _, err := runCLI(t, tc.on()...); err != nil || out != tc.no+"\n" {
				t.Errorf("with a PHP warning: %q, %v; want %q", out, err, tc.no)
			}
		})
	}

	// These two checks give the answer "no" as a wp-cli error.
	for _, tc := range []struct {
		check  checkCase
		stderr string
	}{
		{checkCases[0], "Error: This does not seem to be a WordPress installation.\nThe used path is: /srv/www/\n"},
		{checkCases[7], "Error: Role with ID 'demo' does not exist.\n"},
	} {
		t.Run(tc.check.name()+" answered by an error", func(t *testing.T) {
			for _, stderr := range []string{tc.stderr, inColor(tc.stderr)} {
				sshSiteAnswering(t, "standard", func(string) remoteAnswer { return remoteAnswer{stderr: stderr, status: 1} })
				if out, _, err := runCLI(t, tc.check.on()...); err != nil || out != tc.check.no+"\n" {
					t.Errorf("%q, %v; want %q for %q", out, err, tc.check.no, stderr)
				}
			}
		})
	}

	// Errors with the same words that are no answer.
	for _, tc := range []struct {
		check  checkCase
		stderr string
	}{
		{checkCases[7], "Error: Site 'demo' does not exist.\n"},
		{checkCases[7], "Error: Role with ID 'other' does not exist.\n"},
		{checkCases[7], "Error: Role with ID 'demo' does not exist.\nError: The table wp_options does not exist.\n"},
		{checkCases[0], "Error: demo.php: this does not seem to be a WordPress installation\n"},
	} {
		t.Run(tc.check.name()+" stopped by another error", func(t *testing.T) {
			for _, stderr := range []string{tc.stderr, inColor(tc.stderr)} {
				sshSiteAnswering(t, "standard", func(string) remoteAnswer { return remoteAnswer{stderr: stderr, status: 1} })
				if out, _, err := runCLI(t, tc.check.on()...); err == nil || out != "" {
					t.Errorf("%q, %v; want only an error for %q", out, err, stderr)
				}
			}
		})
	}
}

// TestChecksAnswerInJSON checks the JSON form of both answers.
func TestChecksAnswerInJSON(t *testing.T) {
	for _, tc := range checkCases {
		t.Run(tc.name(), func(t *testing.T) {
			var status uint32
			sshSiteReplying(t, "standard", func(string) (string, uint32) { return "", status })
			for answer, want := range map[uint32]bool{0: true, 1: false} {
				status = answer
				out, _, err := runCLI(t, tc.on("--json")...)
				var got struct {
					Check, Target string
					Result        *bool
				}
				if err != nil || json.Unmarshal([]byte(out), &got) != nil {
					t.Fatalf("exit %d: %q, %v; want JSON", answer, out, err)
				}
				target := strings.Join(tc.argv[2:], "")
				if got.Check != tc.name() || got.Target != target || got.Result == nil || *got.Result != want {
					t.Errorf("exit %d: %s, want %s %q %v", answer, out, tc.name(), target, want)
				}
			}
		})
	}
}
