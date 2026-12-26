package cache

import "time"

// Cache categories for invalidation grouping.
const (
	CategoryPlugins  = "plugins"
	CategoryThemes   = "themes"
	CategoryCore     = "core"
	CategoryUsers    = "users"
	CategoryOptions  = "options"
	CategorySnapshot = "snapshot"
)

// CacheEntry represents a single cached wp-cli query result.
type CacheEntry struct {
	SiteAlias  string
	CacheKey   string
	Command    string // Human-readable: "plugin list --status=active"
	Data       string // JSON blob
	FetchedAt  time.Time
	TTLSeconds int
	Category   string // "plugins", "themes", "core", "users", "options", "snapshot"
}

// SiteSnapshot holds aggregate site state for quick overview.
type SiteSnapshot struct {
	SiteAlias   string
	CoreVersion string
	PHPVersion  string
	PluginCount int
	ThemeCount  int
	DBSize      string
	LastChecked time.Time
}

// CacheStats holds cache statistics for reporting.
type CacheStats struct {
	TotalEntries   int
	ExpiredEntries int
	SiteCount      int
	DBSizeBytes    int64
	Categories     map[string]int // count per category
}
