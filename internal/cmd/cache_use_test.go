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
