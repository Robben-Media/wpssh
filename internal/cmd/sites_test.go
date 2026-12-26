package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSitesDryRunKeepsOverlay checks that previewing sites add and remove
// leaves the saved overlay file as it was.
func TestSitesDryRunKeepsOverlay(t *testing.T) {
	for name, run := range map[string]func(*Globals) error{
		"add group":   (&SitesAddCmd{Alias: "site", AddGroup: "new-group"}).Run,
		"add site":    (&SitesAddCmd{Alias: "other", WPPath: "~/other"}).Run,
		"remove":      (&SitesRemoveCmd{Alias: "site"}).Run,
		"remove none": (&SitesRemoveCmd{Alias: "other"}).Run,
	} {
		t.Run(name, func(t *testing.T) {
			fakeSite(t, "standard")
			path := filepath.Join(os.Getenv("HOME"), ".config", "wpgo", "sites.json")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := stdoutOf(t, func() error { return run(&Globals{DryRun: true}) }); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Errorf("overlay after preview = %s, %v; want %s", after, err, before)
			}
		})
	}
}

// TestSitesAddReachesCommandsUnderXDG checks that an overlay saved by sites
// add is the one commands read when XDG_CONFIG_HOME is not ~/.config.
func TestSitesAddReachesCommandsUnderXDG(t *testing.T) {
	fakeSite(t, "standard")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const wpPath = "/srv/custom-path"
	add := func() error { return (&SitesAddCmd{Alias: "site", WPPath: wpPath}).Run(&Globals{}) }
	if _, err := stdoutOf(t, add); err != nil {
		t.Fatal(err)
	}

	out, err := stdoutOf(t, func() error { return (&SitesShowCmd{Alias: "site"}).Run(&Globals{}) })
	if err != nil || !strings.Contains(out, wpPath) {
		t.Errorf("sites show = %q, %v; want the path %s", out, err, wpPath)
	}
	if cmd, err := dryRunRaw(t, []string{"plugin", "list"}); err != nil || !strings.Contains(cmd, wpPath) {
		t.Errorf("command = %q, %v; want it to run in %s", cmd, err, wpPath)
	}
}
