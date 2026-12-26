package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBatchSelectorsRunNothing checks that --sites and --group reach no server
// at all, whatever the single-site selection is: before, the command ran on
// --site, WPGO_SITE or the default site, even when that site was not selected.
func TestBatchSelectorsRunNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		g    Globals
	}{
		{"sites with a default site", Globals{Sites: []string{"alpha", "beta"}}},
		{"group with a default site", Globals{Group: "all"}},
		{"sites with --site", Globals{Site: "site", Sites: []string{"alpha"}}},
	} {
		for name, run := range map[string]func(*Globals) error{
			"plugin list":   (&PluginListCmd{}).Run,
			"plugin update": (&PluginUpdateCmd{All: true}).Run,
			"raw":           (&RawCmd{Args: []string{"plugin", "list"}}).Run,
		} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				execs := sshSite(t, "standard")
				cfg := filepath.Join(os.Getenv("HOME"), ".config", "wpgo", "config.json")
				if err := os.WriteFile(cfg, []byte(`{"default_site":"site"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				g := tc.g
				g.NoCache, g.Yes = true, true
				err := run(&g)
				if got := execs(); len(got) != 0 {
					t.Errorf("ran %q on a site that was not the selection", got[0].command)
				}
				if err == nil || !strings.Contains(err.Error(), "--site") {
					t.Errorf("err = %v, want a refusal that names --site", err)
				}
			})
		}
	}
}

// TestEmptySelectorsRunNothing checks that a selector given without a value,
// as a script with an unset variable gives it, does not fall back to the
// default site.
func TestEmptySelectorsRunNothing(t *testing.T) {
	for name, argv := range map[string][]string{
		"sites":           {"--sites=", "plugin", "update", "--all"},
		"group":           {"--group=", "plugin", "update", "--all"},
		"group, short":    {"-g", "", "plugin", "update", "--all"},
		"site":            {"--site=", "plugin", "update", "--all"},
		"sites, raw":      {"--sites=", "raw", "plugin", "list"},
		"group, shortcut": {"--group=", "--yes", "update-all"},
		"WPGO_SITES":      {"plugin", "update", "--all"},
		"WPGO_GROUP":      {"plugin", "update", "--all"},
		"WPGO_SITE":       {"plugin", "update", "--all"},
	} {
		t.Run(name, func(t *testing.T) {
			execs := sshSite(t, "standard")
			cfg := filepath.Join(os.Getenv("HOME"), ".config", "wpgo", "config.json")
			if err := os.WriteFile(cfg, []byte(`{"default_site":"site"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(name, "WPGO_") {
				t.Setenv(name, "")
			}
			_, _, err := runCLI(t, argv...)
			if got := execs(); len(got) != 0 {
				t.Errorf("ran %q on the default site", got[0].command)
			}
			if err == nil || !strings.Contains(err.Error(), "--site") {
				t.Errorf("err = %v, want a refusal that names --site", err)
			}
		})
	}
}
