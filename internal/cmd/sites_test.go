package cmd

import (
	"os"
	"path/filepath"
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
