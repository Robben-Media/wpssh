package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/builtbyrobben/wpssh/internal/cache"
)

// cacheFiles returns the bytes of every file in the local cache directory.
func cacheFiles(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(os.Getenv("XDG_CACHE_HOME"), "wpgo", "*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("cache files = %v, %v; want at least the database", files, err)
	}
	var all strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	return all.String()
}

// TestOptionValuesNeverReachTheCache checks that option list prints the live
// values each time and that no value stays on disk, including one that an
// older version stored.
func TestOptionValuesNeverReachTheCache(t *testing.T) {
	const live, old = "live-value-7f3a", "old-value-91bc"
	sshSiteReplying(t, "standard", func(string) (string, uint32) {
		return `[{"option_name":"demo","option_value":"` + live + `","autoload":"on"}]`, 0
	})
	c, err := cache.New(filepath.Join(os.Getenv("XDG_CACHE_HOME"), "wpgo", "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set(&cache.CacheEntry{
		SiteAlias: "site", CacheKey: "old", Command: "option list",
		Data:      `[{"option_name":"demo","option_value":"` + old + `"}]`,
		FetchedAt: time.Now(), TTLSeconds: 1800, Category: cache.CategoryOptions,
	}); err != nil {
		t.Fatal(err)
	}
	c.Close()

	for range 2 {
		out, err := stdoutOf(t, func() error { return (&OptionListCmd{}).Run(&Globals{Site: "site", JSON: true}) })
		if err != nil || !strings.Contains(out, live) {
			t.Fatalf("option list = %q, %v; want the live value", out, err)
		}
	}
	for _, value := range []string{live, old} {
		if strings.Contains(cacheFiles(t), value) {
			t.Errorf("the local cache holds the option value %q", value)
		}
	}
}

// TestDryRunLeavesTheCacheAlone checks the three ways a preview could mix with
// the local cache: storing its own empty result, answering from a stored one
// instead of showing the command, and dropping stored results it changed
// nothing about.
func TestDryRunLeavesTheCacheAlone(t *testing.T) {
	const pluginRows = `[{"name":"demo-plugin","status":"active","update":"none","version":"1.2.3","auto_update":"off"}]`
	lists := map[string]struct {
		run         func(*Globals) error
		reply, want string
	}{
		"plugin list":       {(&PluginListCmd{}).Run, pluginRows, "demo-plugin"},
		"theme list":        {(&ThemeListCmd{}).Run, `[{"name":"demo-theme","status":"active"}]`, "demo-theme"},
		"user list":         {(&UserListCmd{}).Run, `[{"ID":1,"user_login":"demo-user"}]`, "demo-user"},
		"core check-update": {(&CoreCheckUpdateCmd{}).Run, `[{"version":"9.9.9"}]`, "9.9.9"},
	}
	for name, tc := range lists {
		t.Run("first a preview, then "+name, func(t *testing.T) {
			sshSiteReplying(t, "standard", func(string) (string, uint32) { return tc.reply, 0 })
			if _, err := stdoutOf(t, func() error { return tc.run(&Globals{Site: "site", DryRun: true}) }); err != nil {
				t.Fatal(err)
			}
			out, err := stdoutOf(t, func() error { return tc.run(&Globals{Site: "site"}) })
			if err != nil || !strings.Contains(out, tc.want) {
				t.Errorf("after a preview, %s = %q, %v; want %s", name, out, err, tc.want)
			}
		})
	}

	t.Run("stored results", func(t *testing.T) {
		execs := sshSiteReplying(t, "standard", func(string) (string, uint32) { return pluginRows, 0 })
		list := func(g Globals) string {
			t.Helper()
			g.Site = "site"
			out, err := stdoutOf(t, func() error { return (&PluginListCmd{}).Run(&g) })
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		list(Globals{})
		if out := list(Globals{DryRun: true}); strings.Contains(out, "demo-plugin") {
			t.Errorf("preview answered from the cache: %q", out)
		}
		if _, err := stdoutOf(t, func() error {
			return (&PluginActivateCmd{Plugin: "demo-plugin"}).Run(&Globals{Site: "site", DryRun: true})
		}); err != nil {
			t.Fatal(err)
		}
		list(Globals{})
		if got := execs(); len(got) != 1 {
			t.Errorf("the site got %d commands, want 1: previews dropped a stored result", len(got))
		}
	})
}
