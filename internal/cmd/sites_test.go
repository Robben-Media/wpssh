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

// TestSitesCommandsRefuseIgnoredSelectors checks that no sites command accepts
// a selector it would ignore, and that a refused one changes nothing.
func TestSitesCommandsRefuseIgnoredSelectors(t *testing.T) {
	commands := map[string][]string{
		"show":   {"sites", "show", "site"},
		"groups": {"sites", "groups"},
		"add":    {"sites", "add", "site", "--wp-path=~/other"},
		"remove": {"sites", "remove", "site"},
		"test":   {"sites", "test", "site"},
	}
	refused := map[string][]string{
		"list with sites":       {"--sites=site", "sites", "list"},
		"list with empty sites": {"--sites=", "sites", "list"},
		"list with empty group": {"--group=", "sites", "list"},
	}
	for name, argv := range commands {
		for _, selector := range []string{"--sites=site", "--sites=", "--group=all", "--group="} {
			refused[name+" with "+selector] = append([]string{selector}, argv...)
		}
	}
	for name, argv := range refused {
		t.Run(name, func(t *testing.T) {
			fakeSite(t, "standard")
			path := filepath.Join(os.Getenv("HOME"), ".config", "wpgo", "sites.json")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if out, _, err := runCLI(t, argv...); err == nil || out != "" {
				t.Errorf("printed %q, %v; want only a refusal", out, err)
			}
			if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
				t.Errorf("overlay = %s, %v; want it unchanged", after, err)
			}
		})
	}

	for name, argv := range commands {
		t.Run(name+" alone", func(t *testing.T) {
			fakeSite(t, "standard")
			if _, _, err := runCLI(t, argv...); err != nil {
				t.Error(err)
			}
		})
	}
	t.Run("list with a group", func(t *testing.T) {
		fakeSite(t, "standard")
		if out, _, err := runCLI(t, "--group=all", "sites", "list"); err != nil || !strings.Contains(out, "site ") {
			t.Errorf("printed %q, %v; want the site", out, err)
		}
	})
}
