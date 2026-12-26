package cmd

import (
	"strings"
	"testing"
)

// TestUpdateCommandsSendTheChange checks that the four update commands send
// each given field, also an empty one that clears it, and refuse an update
// that names nothing to change.
func TestUpdateCommandsSendTheChange(t *testing.T) {
	for _, tc := range []struct {
		target []string
		fields []string
	}{
		{[]string{"post", "update", "7"}, []string{"post_title", "post_content", "post_excerpt", "post_name"}},
		{[]string{"user", "update", "demo"}, []string{"display_name", "first_name", "last_name", "nickname", "user_url"}},
		{[]string{"comment", "update", "7"}, []string{"comment_content", "comment_author", "comment_author_url"}},
		{[]string{"menu", "item", "update", "7"}, []string{"title", "link", "description", "target", "position"}},
	} {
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
