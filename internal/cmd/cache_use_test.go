package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/builtbyrobben/wpssh/internal/cache"
	"github.com/builtbyrobben/wpssh/internal/wpcli"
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

// TestCacheKeepsInstallationsApart checks that a stored result is reused for
// the installation it came from, and not after the site's path or login
// changes, nor when an older version stored it without saying which it was.
func TestCacheKeepsInstallationsApart(t *testing.T) {
	version := func(t *testing.T) string {
		t.Helper()
		out, _, err := runCLI(t, "-s", "site", "core", "version")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	setup := func(t *testing.T) (execs func() []remoteExec) {
		t.Helper()
		execs = sshSiteReplying(t, "standard", func(command string) (string, uint32) {
			if strings.Contains(command, "staging") {
				return "8.8.8\n", 0
			}
			return "9.9.9\n", 0
		})
		for range 2 {
			if got := version(t); got != "9.9.9" {
				t.Fatalf("core version = %s, want 9.9.9", got)
			}
		}
		if got := len(execs()); got != 1 {
			t.Fatalf("two reads asked the site %d times, want 1", got)
		}
		return execs
	}

	t.Run("new path", func(t *testing.T) {
		setup(t)
		if _, _, err := runCLI(t, "sites", "add", "site", "--wp-path=/srv/staging"); err != nil {
			t.Fatal(err)
		}
		if got := version(t); got != "8.8.8" {
			t.Errorf("core version = %s from the old path, want 8.8.8", got)
		}
	})
	t.Run("new login", func(t *testing.T) {
		execs := setup(t)
		path := filepath.Join(os.Getenv("HOME"), ".ssh", "config")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(b), "User u\n", "User other\n", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		version(t)
		if got := len(execs()); got != 2 {
			t.Errorf("asked the site %d times, want again for the new login", got)
		}
	})
	t.Run("stored by an older version", func(t *testing.T) {
		sshSiteReplying(t, "standard", func(string) (string, uint32) { return "9.9.9\n", 0 })
		c, err := cache.New(filepath.Join(os.Getenv("XDG_CACHE_HOME"), "wpgo", "cache.db"))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Set(&cache.CacheEntry{
			SiteAlias: "site", CacheKey: cache.MakeCacheKey("site", wpcli.New("core", "version").CacheKey()),
			Command: "core version", Data: "7.7.7", FetchedAt: time.Now(), TTLSeconds: 86400, Category: cache.CategoryCore,
		}); err != nil {
			t.Fatal(err)
		}
		c.Close()
		if got := version(t); got != "9.9.9" {
			t.Errorf("core version = %s, want 9.9.9 from the site", got)
		}
	})
}

// TestConfiguredLifetimeEndsACacheEntry checks that cache_ttls decides how
// long a result is reused: not at all at zero, and until then otherwise.
func TestConfiguredLifetimeEndsACacheEntry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ttls      map[string]any
		wantExecs int
	}{
		{"zero", map[string]any{"core": 0}, 2},
		{"an hour", map[string]any{"core": time.Hour}, 1},
		{"other categories only", map[string]any{"plugins": time.Hour}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			execs := sshSiteReplying(t, "standard", func(string) (string, uint32) { return "9.9.9\n", 0 })
			setConfig(t, "cache_ttls", tc.ttls)
			for range 2 {
				if out, _, err := runCLI(t, "-s", "site", "core", "version"); err != nil || out != "9.9.9\n" {
					t.Fatalf("core version = %q, %v", out, err)
				}
			}
			if got := len(execs()); got != tc.wantExecs {
				t.Errorf("two reads asked the site %d times, want %d", got, tc.wantExecs)
			}
		})
	}
}

// TestShorterLifetimeAppliesToStoredResults checks that a result stored before
// the lifetime was shortened is used no longer than the new one allows.
func TestShorterLifetimeAppliesToStoredResults(t *testing.T) {
	for _, tc := range []struct {
		name      string
		now       time.Duration
		wantExecs int
	}{
		{"to zero", 0, 2},
		{"to less than its age", time.Nanosecond, 2},
		{"to more than its age", 30 * time.Minute, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			execs := sshSiteReplying(t, "standard", func(string) (string, uint32) { return "9.9.9\n", 0 })
			for _, lifetime := range []time.Duration{time.Hour, tc.now} {
				setConfig(t, "cache_ttls", map[string]any{"core": lifetime})
				if out, _, err := runCLI(t, "-s", "site", "core", "version"); err != nil || out != "9.9.9\n" {
					t.Fatalf("core version = %q, %v", out, err)
				}
			}
			if got := len(execs()); got != tc.wantExecs {
				t.Errorf("asked the site %d times, want %d", got, tc.wantExecs)
			}
		})
	}
}

// TestDBQueryDropsStoredResults checks that a list read before a database
// query is asked for again after it, also when the query failed part way.
func TestDBQueryDropsStoredResults(t *testing.T) {
	for _, status := range []uint32{0, 1} {
		t.Run(fmt.Sprintf("query exit %d", status), func(t *testing.T) {
			execs := sshSiteReplying(t, "standard", func(command string) (string, uint32) {
				if strings.Contains(command, "db query") {
					return "", status
				}
				return `[{"ID":1,"user_login":"demo-user"}]`, 0
			})
			list := func() {
				t.Helper()
				if _, _, err := runCLI(t, "-s", "site", "user", "list"); err != nil {
					t.Fatal(err)
				}
			}
			list()
			if _, _, err := runCLI(t, "-s", "site", "db", "query", "UPDATE wp_users SET display_name = 'x'"); (err != nil) != (status != 0) {
				t.Fatalf("db query: %v", err)
			}
			list()
			if got := len(execs()); got != 3 {
				t.Errorf("the site got %d commands, want the list, the query and the list again", got)
			}
		})
	}
}

// TestChangeWithoutCacheDropsStoredResults checks that a change made with
// --no-cache leaves no outdated list for the next command, that a preview of
// one drops nothing, and that --no-cache creates no cache of its own.
func TestChangeWithoutCacheDropsStoredResults(t *testing.T) {
	execs := sshSiteReplying(t, "standard", func(string) (string, uint32) { return "[]", 0 })
	run := func(wantExecs int, argv ...string) {
		t.Helper()
		before := len(execs())
		if _, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...); err != nil {
			t.Fatal(err)
		}
		if got := len(execs()) - before; got != wantExecs {
			t.Errorf("%v asked the site %d times, want %d", argv, got, wantExecs)
		}
	}
	run(1, "--no-cache", "plugin", "activate", "demo")
	if db := filepath.Join(os.Getenv("XDG_CACHE_HOME"), "wpgo", "cache.db"); fileExists(db) {
		t.Errorf("--no-cache created %s", db)
	}
	run(1, "plugin", "list")
	run(0, "plugin", "list")
	run(0, "--no-cache", "--dry-run", "plugin", "activate", "demo")
	run(0, "plugin", "list")
	run(1, "--no-cache", "plugin", "activate", "demo")
	run(1, "plugin", "list")
}
