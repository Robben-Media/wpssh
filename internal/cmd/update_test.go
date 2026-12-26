package cmd

import (
	"fmt"
	"strings"
	"testing"
)

// updateCases are the update commands and the fields each can change.
var updateCases = []struct {
	target []string
	fields []string
}{
	{[]string{"post", "update", "7"}, []string{"post_title", "post_content", "post_excerpt", "post_name"}},
	{[]string{"user", "update", "demo"}, []string{"display_name", "first_name", "last_name", "nickname", "user_url"}},
	{[]string{"comment", "update", "7"}, []string{"comment_content", "comment_author", "comment_author_url"}},
	{[]string{"menu", "item", "update", "7"}, []string{"title", "link", "description", "target", "position"}},
}

// TestUpdateCommandsSendTheChange checks that the four update commands send
// each given field, also an empty one that clears it, and refuse an update
// that names nothing to change.
func TestUpdateCommandsSendTheChange(t *testing.T) {
	for _, tc := range updateCases {
		name := strings.Join(tc.target, " ")
		t.Run(name, func(t *testing.T) {
			execs := sshSite(t, "standard")
			on := func(flags ...string) error {
				_, _, err := runCLI(t, append(append([]string{"-s", "site"}, tc.target...), flags...)...)
				return err
			}
			if err := on(); err == nil || !strings.Contains(err.Error(), "--"+tc.fields[0]) {
				t.Errorf("without a field: %v, want a refusal that names --%s", err, tc.fields[0])
			}
			if got := execs(); len(got) != 0 {
				t.Fatalf("sent %q, which changes nothing", got[0].command)
			}
			for i, field := range tc.fields {
				for j, value := range []string{"new value", ""} {
					if err := on("--" + field + "=" + value); err != nil {
						t.Fatal(err)
					}
					sent := execs()[2*i+j].command
					if !strings.HasSuffix(sent, " --"+field+"='"+value+"'") || strings.Count(sent, " --") != 1 {
						t.Errorf("sent %q, want only --%s=%q", sent, field, value)
					}
				}
			}
		})
	}
}

// TestUserUpdateReportsAnUnknownUser checks that an update of a user that the
// site does not have fails. wp-cli before 2.12 only warns about it.
func TestUserUpdateReportsAnUnknownUser(t *testing.T) {
	const warning = "Invalid user ID, email or login: 'demo'\n"
	for name, tc := range map[string]struct {
		answer remoteAnswer
		fails  bool
	}{
		"old wp-cli":          {remoteAnswer{stderr: "Warning: " + warning}, true},
		"old wp-cli in color": {remoteAnswer{stderr: "\x1b[33mWarning:\x1b[0m " + warning}, true},
		"new wp-cli":          {remoteAnswer{stderr: "Warning: " + warning + "Error: No valid users found.\n", status: 1}, true},
		"another warning":     {remoteAnswer{stdout: "Success: Updated user 5.\n", stderr: "Warning: Something else.\n"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			sshSiteAnswering(t, "standard", func(string) remoteAnswer { return tc.answer })
			out, _, err := runCLI(t, "-s", "site", "user", "update", "demo", "--first_name=x")
			if (err != nil) != tc.fails || out != tc.answer.stdout {
				t.Errorf("%q, %v; want failure %v", out, err, tc.fails)
			}
			if tc.fails && (err == nil || !strings.Contains(err.Error(), "Invalid user ID")) {
				t.Errorf("%v does not name the unknown user", err)
			}
		})
	}
}

// TestUpdateCommandsIgnoreTheEnvironment checks that a WPGO_ variable, empty or
// not, neither adds a change to an update nor stands in for one.
func TestUpdateCommandsIgnoreTheEnvironment(t *testing.T) {
	for _, tc := range updateCases {
		for _, inherited := range []string{"", "inherited"} {
			t.Run(fmt.Sprintf("%s with %q", strings.Join(tc.target, " "), inherited), func(t *testing.T) {
				execs := sshSite(t, "standard")
				for _, field := range tc.fields {
					t.Setenv("WPGO_"+strings.ToUpper(field), inherited)
				}
				update := append([]string{"-s", "site"}, tc.target...)
				if _, _, err := runCLI(t, update...); err == nil || len(execs()) != 0 {
					t.Errorf("without a field: %v, sent %d commands; want a refusal", err, len(execs()))
				}
				if _, _, err := runCLI(t, append(update, "--"+tc.fields[0]+"=new")...); err != nil {
					t.Fatal(err)
				}
				got := execs()
				if sent := got[len(got)-1].command; !strings.HasSuffix(sent, " --"+tc.fields[0]+"='new'") || strings.Count(sent, " --") != 1 {
					t.Errorf("sent %q, want only --%s", sent, tc.fields[0])
				}
			})
		}
	}
}
