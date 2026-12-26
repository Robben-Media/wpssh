package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/builtbyrobben/wpssh/internal/registry"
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
		"test":   {"--dry-run", "sites", "test", "site"},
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

// TestSitesCommandsChangeBothFilesOrNone checks that sites add and remove
// leave both files, and the target of the next command, as they were when one
// of the two cannot be saved.
func TestSitesCommandsChangeBothFilesOrNone(t *testing.T) {
	const placed, group = `{"wp_path":"~/staging","host_type":"wpengine"}`, `{"groups":["clients"]}`
	commands := map[string][]string{
		"add":    {"sites", "add", "site", "--wp-path=~/live"},
		"remove": {"sites", "remove", "site"},
	}
	for name, argv := range commands {
		for locked, where := range []string{"XDG", "~/.config"} {
			for _, saved := range [][2]string{{placed, group}, {group, placed}, {placed, placed}} {
				t.Run(name+" with a read-only "+where, func(t *testing.T) {
					files := twoSitesFiles(t, saved[0], saved[1])
					state := func() string {
						var all []string
						for _, file := range files {
							b, err := os.ReadFile(file)
							if err != nil {
								t.Fatal(err)
							}
							entries, err := os.ReadDir(filepath.Dir(file))
							if err != nil {
								t.Fatal(err)
							}
							all = append(all, string(b))
							for _, e := range entries {
								all = append(all, e.Name())
							}
						}
						return strings.Join(all, "\n")
					}
					before := state()

					dir := filepath.Dir(files[locked])
					if err := os.Chmod(dir, 0o500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
					if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
						f.Close()
						t.Skip("this user can write to a read-only directory")
					}

					out, _, err := runCLI(t, argv...)
					if err == nil || out != "" {
						t.Fatalf("printed %q, %v; want only an error", out, err)
					}
					if !strings.Contains(err.Error(), "nothing was changed") || !strings.Contains(err.Error(), files[locked]) {
						t.Errorf("err = %q, want it to say that nothing changed and name %s", err, files[locked])
					}
					if after := state(); after != before {
						t.Errorf("files are now:\n%s\nwant:\n%s", after, before)
					}
					if _, preview, err := runCLI(t, "-s", "site", "--dry-run", "plugin", "list"); err != nil || !strings.Contains(preview, "'staging'") {
						t.Errorf("next command = %q, %v; want it to run in ~/staging", preview, err)
					}
				})
			}
		}
	}
}

// TestSitesCommandsAtTheSameMoment checks that several sites add and sites
// remove runs at once keep each other's changes, with one sites.json file and
// with two.
func TestSitesCommandsAtTheSameMoment(t *testing.T) {
	const runs = 10
	alias := func(kind string, i int) string { return fmt.Sprintf("%s-%d", kind, i) }
	for _, two := range []bool{false, true} {
		t.Run(fmt.Sprintf("two files %v", two), func(t *testing.T) {
			saved := registry.Metadata{Sites: map[string]registry.SiteOverlay{}}
			for i := range runs {
				saved.Sites[alias("known", i)] = registry.SiteOverlay{Groups: []string{"g"}}
				saved.Sites[alias("gone", i)] = registry.SiteOverlay{WPPath: "~/gone"}
			}
			data, err := json.Marshal(saved)
			if err != nil {
				t.Fatal(err)
			}
			files := twoSitesFiles(t, "{}", "{}")
			for _, file := range files {
				if err := os.WriteFile(file, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			paths := files[:]
			if !two {
				t.Setenv("XDG_CONFIG_HOME", "")
				paths = files[1:]
			}

			commands := make([]func(*Globals) error, 0, 3*runs)
			for i := range runs {
				commands = append(commands,
					(&SitesAddCmd{Alias: alias("known", i), WPPath: "~/staging"}).Run,
					(&SitesAddCmd{Alias: alias("new", i), WPPath: "~/staging"}).Run,
					(&SitesRemoveCmd{Alias: alias("gone", i)}).Run)
			}
			if _, err := stdoutOf(t, func() error {
				errs := make([]error, len(commands))
				var wg sync.WaitGroup
				for i, run := range commands {
					wg.Go(func() { errs[i] = run(&Globals{}) })
				}
				wg.Wait()
				return errors.Join(errs...)
			}); err != nil {
				t.Fatal(err)
			}

			for n, path := range paths {
				got, err := registry.LoadMetadata(path)
				if err != nil {
					t.Fatal(err)
				}
				for i := range runs {
					if o := got.Sites[alias("known", i)]; o.WPPath != "~/staging" || len(o.Groups) != 1 {
						t.Errorf("file %d: %s = %+v, want the new path and the old group", n, alias("known", i), o)
					}
					if o := got.Sites[alias("new", i)]; n == 0 && o.WPPath != "~/staging" {
						t.Errorf("file %d lost the path of %s", n, alias("new", i))
					}
					if _, ok := got.Sites[alias("gone", i)]; ok {
						t.Errorf("file %d: %s is back", n, alias("gone", i))
					}
				}
			}
		})
	}
}

// TestSitesFilesThatAreOneFile checks both commands when the directory under
// XDG_CONFIG_HOME is a link to the one in ~/.config.
func TestSitesFilesThatAreOneFile(t *testing.T) {
	files := twoSitesFiles(t, `{}`, `{"host_type":"wpengine"}`)
	if err := os.RemoveAll(filepath.Dir(files[0])); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(files[1]), filepath.Dir(files[0])); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "sites", "add", "site", "--wp-path=~/live"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "sites", "show", "site"); err != nil || !strings.Contains(out, "~/live") || !strings.Contains(out, "wpengine") {
		t.Errorf("sites show = %q, %v; want the new path and the saved host type", out, err)
	}
	if _, _, err := runCLI(t, "sites", "remove", "site"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(files[1]); err != nil || strings.Contains(string(b), "wpengine") {
		t.Errorf("saved after remove: %s, %v", b, err)
	}
}

// TestSitesFileBehindABrokenLinkStopsTheCommand checks that a sites.json whose
// link leads nowhere for now is not taken for a site without settings: nothing
// is saved, no command is sent to the default path, and the settings apply
// again once the target is back.
func TestSitesFileBehindABrokenLinkStopsTheCommand(t *testing.T) {
	const placed, group = `{"wp_path":"~/staging","host_type":"wpengine"}`, `{"groups":["clients"]}`
	commands := map[string][]string{
		"add":     {"sites", "add", "site", "--add-group=other"},
		"remove":  {"sites", "remove", "site"},
		"preview": {"-s", "site", "--dry-run", "plugin", "update", "akismet"},
	}
	for name, argv := range commands {
		for linked, where := range []string{"XDG", "~/.config"} {
			for _, part := range []string{"file", "folder"} {
				t.Run(name+" with a broken "+part+" link in "+where, func(t *testing.T) {
					saved := [2]string{group, group}
					saved[linked] = placed
					files := twoSitesFiles(t, saved[0], saved[1])
					link := files[linked]
					if part == "folder" {
						link = filepath.Dir(link)
					}
					target := filepath.Join(t.TempDir(), "target")
					away := target + ".away"
					if err := os.Rename(link, away); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, link); err != nil {
						t.Fatal(err)
					}
					other := files[1-linked]
					before, err := os.ReadFile(other)
					if err != nil {
						t.Fatal(err)
					}

					out, preview, err := runCLI(t, argv...)
					if err == nil || out != "" || strings.Contains(preview, "public_html") {
						t.Errorf("printed %q and %q, %v; want only an error", out, preview, err)
					} else if !strings.Contains(err.Error(), link) {
						t.Errorf("err = %q, want it to name %s", err, link)
					}
					if after, err := os.ReadFile(other); err != nil || string(after) != string(before) {
						t.Errorf("%s = %s, %v; want it unchanged", other, after, err)
					}
					if to, err := os.Readlink(link); err != nil || to != target {
						t.Fatalf("link = %q, %v; want it unchanged", to, err)
					}

					if err := os.Rename(away, target); err != nil {
						t.Fatal(err)
					}
					_, preview, err = runCLI(t, "-s", "site", "--dry-run", "-v", "plugin", "update", "akismet")
					if err != nil || !strings.Contains(preview, "'staging'") || !strings.Contains(preview, "[adapter: wpengine]") {
						t.Errorf("next command = %q, %v; want ~/staging on WP Engine", preview, err)
					}
				})
			}
		}
	}
}

// TestSitesGroupsListsEveryGroup checks that a group from setup is listed with
// its members, next to the built-in ones and those from site metadata.
func TestSitesGroupsListsEveryGroup(t *testing.T) {
	fakeSite(t, "standard")
	setConfig(t, "groups", map[string]any{"mine": map[string]any{"aliases": []string{"site"}}, "empty": map[string]any{}})
	if _, _, err := runCLI(t, "sites", "add", "site", "--add-group=clients"); err != nil {
		t.Fatal(err)
	}

	out, _, err := runCLI(t, "--json", "sites", "groups")
	if err != nil {
		t.Fatal(err)
	}
	var counts map[string]int
	if err := json.Unmarshal([]byte(out), &counts); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := map[string]int{"all": 1, "clients": 1, "empty": 0, "mine": 1, "prime-vps": 1, "wpengine": 0}
	if !maps.Equal(counts, want) {
		t.Errorf("groups = %v, want %v", counts, want)
	}

	if out, _, err := runCLI(t, "sites", "groups"); err != nil || !regexp.MustCompile(`(?m)^mine +1$`).MatchString(out) {
		t.Errorf("table = %q, %v; want the group mine with 1 site", out, err)
	}
}

// TestSitesJSONHoldsTheAskedFields checks that --fields limits the JSON of
// sites list and sites show, and that without it every field is there.
func TestSitesJSONHoldsTheAskedFields(t *testing.T) {
	fakeSite(t, "standard")
	for _, tc := range []struct {
		argv []string
		want string
	}{
		{[]string{"sites", "list"}, `[{"Alias":"site","Port":22}]`},
		{[]string{"sites", "show", "site"}, `{"Alias":"site","Port":22}`},
	} {
		out, _, err := runCLI(t, append([]string{"--json", "--fields=alias,port"}, tc.argv...)...)
		var got bytes.Buffer
		if err != nil || json.Compact(&got, []byte(out)) != nil || strings.TrimSpace(got.String()) != tc.want {
			t.Errorf("%v = %s, %v; want %s", tc.argv, out, err, tc.want)
		}
		if out, _, err := runCLI(t, append([]string{"--json"}, tc.argv...)...); err != nil || !strings.Contains(out, `"Hostname": "192.0.2.10"`) {
			t.Errorf("%v without --fields = %s, %v; want every field", tc.argv, out, err)
		}
	}
}

// TestHostTypeIgnoresCase checks that sites list finds a WP Engine site in its
// group and names its type, however the type or the hostname is spelled.
func TestHostTypeIgnoresCase(t *testing.T) {
	for name, tc := range map[string]struct{ hostType, hostname string }{
		"saved type": {"WPEngine", "192.0.2.10"},
		"hostname":   {"auto", "MYSITE.SSH.WPENGINE.NET"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeSite(t, tc.hostType)
			config := "Host site\n  HostName " + tc.hostname + "\n  User u\n"
			if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ssh", "config"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, _, err := runCLI(t, "sites", "list", "--group=wpengine"); err != nil || !regexp.MustCompile(`(?m)^site .* wpengine `).MatchString(out) {
				t.Errorf("sites list --group=wpengine = %q, %v; want the site", out, err)
			}
			if _, preview, err := runCLI(t, "-s", "site", "--dry-run", "option", "update", "blogname", "My Site"); err == nil {
				t.Errorf("sent a value that WP Engine changes: %q", preview)
			}
		})
	}
}

// TestSavedStandardTypeIsKept checks that sites add --host-type=standard holds
// for a WP Engine hostname too, and that the checks for its gateway stay on.
func TestSavedStandardTypeIsKept(t *testing.T) {
	fakeSite(t, "auto")
	config := "Host site\n  HostName demo.ssh.wpengine.net\n  User u\n"
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ssh", "config"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	hostType := func(want string) {
		t.Helper()
		if out, _, err := runCLI(t, "sites", "show", "site"); err != nil || !regexp.MustCompile(`Host Type: +`+want+`\n`).MatchString(out) {
			t.Errorf("sites show = %q, %v; want type %s", out, err, want)
		}
	}
	refuses := func() {
		t.Helper()
		for _, argv := range [][]string{
			{"option", "update", "blogname", "My Site"},
			{"raw", "option", "update", "blogname", "'$(id)'"},
		} {
			if _, preview, err := runCLI(t, append([]string{"-s", "site", "--dry-run"}, argv...)...); err == nil {
				t.Errorf("sent a value that the gateway changes: %q", preview)
			}
		}
	}

	hostType("wpengine")
	refuses()
	if _, _, err := runCLI(t, "sites", "add", "site", "--host-type=standard"); err != nil {
		t.Fatal(err)
	}
	hostType("standard")
	refuses()
}

// TestSitesListWithoutAMatchIsAnEmptyList checks the JSON for a group that no
// site is in.
func TestSitesListWithoutAMatchIsAnEmptyList(t *testing.T) {
	fakeSite(t, "standard")
	if out, _, err := runCLI(t, "--json", "sites", "list", "--group=none"); err != nil || out != "[]\n" {
		t.Errorf("sites list = %q, %v; want []", out, err)
	}
}

// TestSitesTestLogsIn checks that sites test logs in to the site, and fails
// when the login or the command on the site does.
func TestSitesTestLogsIn(t *testing.T) {
	delay := testAllDelay
	testAllDelay = 0
	t.Cleanup(func() { testAllDelay = delay })

	var status atomic.Uint32
	execs := sshSiteReplying(t, "standard", func(string) (string, uint32) { return "", status.Load() })
	file := filepath.Join(os.Getenv("HOME"), ".ssh", "config")
	entries, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing listens on port 1.
	entries = append(entries, "Host offline\n  HostName 127.0.0.1\n  Port 1\n  User u\n"...)
	if err := os.WriteFile(file, entries, 0o600); err != nil {
		t.Fatal(err)
	}

	if out, _, err := runCLI(t, "--json", "sites", "test", "site"); err != nil || !strings.Contains(out, `"status": "ok"`) {
		t.Errorf("site: %q, %v; want ok", out, err)
	}
	if got := len(execs()); got != 1 {
		t.Errorf("the server ran %d commands, want 1", got)
	}
	if out, _, err := runCLI(t, "--json", "sites", "test", "offline"); err == nil || !strings.Contains(out, `"status": "failed"`) {
		t.Errorf("offline: %q, %v; want a failure", out, err)
	}
	out, _, err := runCLI(t, "--plain", "sites", "test", "--all")
	if err == nil || !strings.Contains(out, "site\t127.0.0.1\tok") || !strings.Contains(out, "offline\t127.0.0.1\tfailed") {
		t.Errorf("--all: %q, %v; want both outcomes and an error", out, err)
	}
	if _, _, err := runCLI(t, "sites", "test", "site", "--all"); err == nil {
		t.Error("an alias with --all was accepted")
	}

	status.Store(1)
	if out, _, err := runCLI(t, "--json", "sites", "test", "site"); err == nil || !strings.Contains(out, `"status": "failed"`) {
		t.Errorf("failing command: %q, %v; want a failure", out, err)
	}
	before := len(execs())
	if _, preview, err := runCLI(t, "--dry-run", "sites", "test", "--all"); err != nil || !strings.Contains(preview, "offline") || len(execs()) != before {
		t.Errorf("dry run: %q, %v; want a list and no login", preview, err)
	}
}
