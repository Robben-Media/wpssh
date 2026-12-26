package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/builtbyrobben/wpssh/internal/config"
)

func TestParseCSV(t *testing.T) {
	got := parseCSV(" alpha, beta,alpha , , gamma ")
	want := []string{"alpha", "beta", "gamma"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseCSV: got %#v, want %#v", got, want)
	}
}

func TestApplySetupFlags(t *testing.T) {
	cfg := config.DefaultConfig()
	cmd := &SetupCmd{
		DefaultSite:   "site-a",
		DefaultFormat: "json",
	}

	changed, err := applySetupFlags(&cfg, cmd)
	if err != nil {
		t.Fatalf("applySetupFlags: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true")
	}
	if cfg.DefaultSite != "site-a" {
		t.Fatalf("DefaultSite: got %q", cfg.DefaultSite)
	}
	if cfg.DefaultFormat != "json" {
		t.Fatalf("DefaultFormat: got %q", cfg.DefaultFormat)
	}
}

func TestApplySetupFlags_InvalidFormat(t *testing.T) {
	cfg := config.DefaultConfig()
	cmd := &SetupCmd{DefaultFormat: "xml"}

	changed, err := applySetupFlags(&cfg, cmd)
	if err == nil {
		t.Fatal("expected error")
	}
	if changed {
		t.Fatal("expected changed=false")
	}
}

func TestSetupRunWithIO_NonInteractiveSavesConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	cmd := &SetupCmd{
		DefaultSite:    "prod-main",
		DefaultFormat:  "plain",
		NonInteractive: true,
	}
	globals := &Globals{}

	var out bytes.Buffer
	if err := cmd.runWithIO(globals, bytes.NewBuffer(nil), &out); err != nil {
		t.Fatalf("runWithIO: %v", err)
	}

	cfgPath := filepath.Join(tmp, "wpgo", "config.json")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.DefaultSite != "prod-main" {
		t.Fatalf("DefaultSite: got %q", cfg.DefaultSite)
	}
	if cfg.DefaultFormat != "plain" {
		t.Fatalf("DefaultFormat: got %q", cfg.DefaultFormat)
	}
}

// TestSetupDryRunWritesNothing checks that a setup preview shows the new
// values and leaves the saved config, or its absence, as it was.
func TestSetupDryRunWritesNothing(t *testing.T) {
	for _, saved := range []string{`{"default_site":"old-site","default_format":"table"}`, ""} {
		t.Run("saved="+saved, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			for _, v := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
				t.Setenv(v, "")
			}
			cfgPath := filepath.Join(home, ".config", "wpgo", "config.json")
			if saved != "" {
				if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cfgPath, []byte(saved), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			cmd := &SetupCmd{DefaultSite: "new-site", DefaultFormat: "json", NonInteractive: true}
			var out bytes.Buffer
			if err := cmd.runWithIO(&Globals{DryRun: true}, bytes.NewBuffer(nil), &out); err != nil {
				t.Fatal(err)
			}

			if !strings.Contains(out.String(), "[dry-run]") || !strings.Contains(out.String(), "new-site") {
				t.Errorf("preview = %q, want a [dry-run] line and the new site", out.String())
			}
			got, err := os.ReadFile(cfgPath)
			if saved == "" {
				if entries, _ := os.ReadDir(home); len(entries) != 0 {
					t.Errorf("preview created %v in an empty home", entries)
				}
			} else if err != nil || string(got) != saved {
				t.Errorf("config after preview = %q, %v; want it unchanged", got, err)
			}
		})
	}
}

// TestSetupRefusesIgnoredSelectors checks that setup refuses the selectors it
// would ignore, given as a flag or as a variable, and saves nothing.
func TestSetupRefusesIgnoredSelectors(t *testing.T) {
	for name, argv := range map[string][]string{
		"sites":            {"--sites=alpha,beta"},
		"group":            {"--group=all"},
		"empty sites":      {"--sites="},
		"empty group":      {"--group="},
		"empty site":       {"--site="},
		"empty WPGO_SITES": nil,
		"empty WPGO_GROUP": nil,
		"empty WPGO_SITE":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			for _, v := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
				t.Setenv(v, "")
			}
			if _, variable, ok := strings.Cut(name, " WPGO_"); ok {
				t.Setenv("WPGO_"+variable, "")
			}
			out, _, err := runCLI(t, append(argv, "setup", "--non-interactive", "--default-site=new-site")...)
			if err == nil || !strings.Contains(err.Error(), "--site") {
				t.Errorf("err = %v, want a refusal that names --site", err)
			}
			if entries, _ := os.ReadDir(home); len(entries) != 0 || out != "" {
				t.Errorf("printed %q and created %v, want nothing", out, entries)
			}
		})
	}
}

// TestSetupDefaultSitePrompt checks what an answer to the default site prompt
// does to a saved alias: a blank one clears it, as the prompt says.
func TestSetupDefaultSitePrompt(t *testing.T) {
	for answer, want := range map[string]string{"": "", "other": "other", "site": "site"} {
		t.Run("answer "+answer, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.DefaultSite = "site"
			var out strings.Builder
			// Yes to the site, the answer, then no to every other section.
			changed, err := runInteractiveSetup(&cfg, strings.NewReader("y\n"+answer+"\n"+strings.Repeat("n\n", 4)), &out)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DefaultSite != want || changed != (want != "site") {
				t.Errorf("default site = %q, changed %v; want %q\n%s", cfg.DefaultSite, changed, want, out.String())
			}
			if !strings.Contains(out.String(), "site, blank to clear") {
				t.Errorf("the prompt does not show the saved alias:\n%s", out.String())
			}
		})
	}
}

// TestSetupAnswersInJSON checks that setup prints one JSON value in JSON mode
// for each of its three outcomes.
func TestSetupAnswersInJSON(t *testing.T) {
	fakeSite(t, "standard")
	for _, tc := range []struct {
		status string
		flags  []string
	}{
		{"dry-run", []string{"--dry-run", "--default-site=site"}},
		{"saved", []string{"--default-site=site"}},
		{"unchanged", nil},
	} {
		out, _, err := runCLI(t, append([]string{"--json", "setup", "--non-interactive"}, tc.flags...)...)
		var got struct {
			Status, Path string
			Config       struct {
				DefaultSite string `json:"default_site"`
			}
		}
		if err != nil || json.Unmarshal([]byte(out), &got) != nil {
			t.Fatalf("%s: %q, %v; want JSON", tc.status, out, err)
		}
		if got.Status != tc.status || got.Path != configPath() || got.Config.DefaultSite != "site" {
			t.Errorf("%s: %s, want that status, the path and the default site", tc.status, out)
		}
	}
}

// TestSetupSavesAnEmptyGroup checks that adding a group without aliases counts
// as a change, and that leaving a saved group as it is does not.
func TestSetupSavesAnEmptyGroup(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DefaultSite = "site"
	add := func() bool {
		t.Helper()
		// No to the other sections, yes to groups, then one group with no alias.
		changed, err := runInteractiveSetup(&cfg, strings.NewReader(strings.Repeat("n\n", 4)+"y\nmine\n\n\n"), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if _, ok := cfg.Groups["mine"]; ok || !add() {
		t.Error("a new group without aliases is not a change, so setup does not save it")
	}
	if add() {
		t.Error("an unchanged group is a change")
	}
}
