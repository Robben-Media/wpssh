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

// twoSitesFiles saves an overlay for the test site in each of the two files
// that can hold one when XDG_CONFIG_HOME is not ~/.config, and returns their
// paths: first the one there, then ~/.config/wpgo/sites.json.
func twoSitesFiles(t *testing.T, xdg, home string) (files [2]string) {
	t.Helper()
	fakeSite(t, "standard")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	files = [2]string{
		filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "wpgo", "sites.json"),
		filepath.Join(os.Getenv("HOME"), ".config", "wpgo", "sites.json"),
	}
	for i, overlay := range []string{xdg, home} {
		if err := os.MkdirAll(filepath.Dir(files[i]), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(files[i], []byte(`{"sites":{"site":`+overlay+`}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// TestTwoSitesFilesCompleteEachOther checks that a setting saved in only one
// of the two files applies, whichever file has it: the path a command runs in,
// and the host type that decides which values it refuses.
func TestTwoSitesFilesCompleteEachOther(t *testing.T) {
	const placed, group = `{"wp_path":"~/staging","host_type":"wpengine"}`, `{"groups":["clients"]}`
	for name, files := range map[string][2]string{
		"settings in ~/.config": {group, placed},
		"settings under XDG":    {placed, group},
		"settings in both":      {placed, `{"wp_path":"~/staging","host_type":"wpengine","groups":["clients"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			twoSitesFiles(t, files[0], files[1])
			_, preview, err := runCLI(t, "-s", "site", "--dry-run", "plugin", "list")
			if err != nil || !strings.Contains(preview, `cd "$HOME"/'staging' &&`) {
				t.Errorf("command = %q, %v; want it to run in ~/staging", preview, err)
			}
			if _, preview, err := runCLI(t, "-s", "site", "--dry-run", "option", "update", "blogname", "My Site"); err == nil {
				t.Errorf("sent a value that WP Engine changes: %q", preview)
			}
			if out, _, err := runCLI(t, "sites", "list", "--group=clients"); err != nil || !strings.Contains(out, "site ") {
				t.Errorf("sites list --group = %q, %v; want the site", out, err)
			}
		})
	}
}

// TestContradictingSitesFilesStopTheCommand checks that nothing runs when the
// two files disagree about where or how to run it, that the error names both
// values and files, and that saving the right value settles it.
func TestContradictingSitesFilesStopTheCommand(t *testing.T) {
	for _, tc := range []struct {
		name, xdg, home string
		values          []string
		settle          string // the sites add flag that settles it
	}{
		{"path", `{"wp_path":"~/live"}`, `{"wp_path":"~/staging"}`, []string{"~/live", "~/staging"}, "--wp-path=~/staging"},
		{"host type", `{"host_type":"standard"}`, `{"host_type":"wpengine"}`, []string{"standard", "wpengine"}, "--host-type=wpengine"},
		{"rate limit", `{"rate_limit":{"max_conns":2}}`, `{"rate_limit":{"max_conns":5}}`, []string{"2", "5"}, ""},
		{"tag", `{"tags":{"env":"live"}}`, `{"tags":{"env":"staging"}}`, []string{"live", "staging"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := twoSitesFiles(t, tc.xdg, tc.home)
			for _, argv := range [][]string{
				{"-s", "site", "--dry-run", "plugin", "list"},
				{"sites", "show", "site"},
				{"sites", "list"},
			} {
				out, preview, err := runCLI(t, argv...)
				if err == nil || out != "" || preview != "" {
					t.Errorf("%v: printed %q %q, %v; want only an error", argv, out, preview, err)
					continue
				}
				for _, want := range append(tc.values, files[0], files[1]) {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%v: err = %q, want it to name %s", argv, err, want)
					}
				}
			}
			if tc.settle == "" {
				return
			}
			if _, _, err := runCLI(t, "sites", "add", "site", tc.settle); err != nil {
				t.Fatal(err)
			}
			_, value, _ := strings.Cut(tc.settle, "=")
			if out, _, err := runCLI(t, "sites", "show", "site"); err != nil || !strings.Contains(out, value) {
				t.Errorf("after sites add, sites show = %q, %v; want %s", out, err, value)
			}
		})
	}
}

// TestSitesRemoveReachesBothFiles checks that a removed overlay does not keep
// applying from the other file.
func TestSitesRemoveReachesBothFiles(t *testing.T) {
	twoSitesFiles(t, `{"groups":["clients"]}`, `{"wp_path":"~/staging"}`)
	if _, _, err := runCLI(t, "sites", "remove", "site"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "sites", "show", "site"); err != nil || strings.Contains(out, "staging") || strings.Contains(out, "clients") {
		t.Errorf("sites show = %q, %v; want no saved settings", out, err)
	}
}
