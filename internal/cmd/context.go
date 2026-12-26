package cmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/builtbyrobben/wpssh/internal/adapter"
	"github.com/builtbyrobben/wpssh/internal/cache"
	"github.com/builtbyrobben/wpssh/internal/config"
	"github.com/builtbyrobben/wpssh/internal/outfmt"
	"github.com/builtbyrobben/wpssh/internal/registry"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
	"github.com/builtbyrobben/wpssh/internal/wpcli"
)

// RunContext wires together all the services needed to execute a wp-cli command.
type RunContext struct {
	Registry  *registry.Registry
	Config    *config.Config
	SSHClient *internalssh.SSHClient
	Cache     *cache.Cache
	Formatter *outfmt.Formatter
	Globals   *Globals
	Stdout    io.Writer
	Stderr    io.Writer
}

// NewRunContext builds a fully wired RunContext from Globals.
// The caller must call Close() when done to release SSH connections and cache.
// It refuses --sites, --group and an empty --site, see checkOneSite.
func NewRunContext(g *Globals) (*RunContext, error) {
	if err := g.checkOneSite(); err != nil {
		return nil, err
	}
	paths := config.DefaultPaths()
	cfg, err := config.Load(paths.ConfigFile())
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	reg, err := registry.NewRegistry(registry.RegistryOptions{
		UserGroups: cfg.UserGroups(),
		OnlyAlias:  cmp.Or(g.Site, cfg.DefaultSite),
	})
	if err != nil {
		return nil, fmt.Errorf("build registry: %w", err)
	}

	limiter := internalssh.NewRateLimiter(adapter.HostConfigs(cfg, reg.List()))
	pool := internalssh.NewPool(limiter, 5*time.Minute)
	sshClient := internalssh.NewSSHClient(pool)

	// A preview runs nothing, so it has no result to store, must not answer
	// from an earlier one and changes nothing that would outdate one.
	var cacheStore *cache.Cache
	if !g.NoCache && !g.DryRun {
		cacheStore, err = cache.New(paths.CacheDB())
		if err != nil {
			// Non-fatal: proceed without cache.
			fmt.Fprintf(os.Stderr, "warning: cache unavailable: %v\n", err)
		}
	}

	formatter := outfmt.NewWithWriter(g.JSON, g.Plain, g.Fields, stdout)

	return &RunContext{
		Registry:  reg,
		Config:    cfg,
		SSHClient: sshClient,
		Cache:     cacheStore,
		Formatter: formatter,
		Globals:   g,
		Stdout:    stdout,
		Stderr:    os.Stderr,
	}, nil
}

// Close releases resources held by the RunContext.
func (rc *RunContext) Close() {
	if rc.SSHClient != nil {
		rc.SSHClient.Close()
	}
	if rc.Cache != nil {
		rc.Cache.Close()
	}
}

// ResolveSite resolves the target site from --site flag or config default.
func (rc *RunContext) ResolveSite() (*registry.Site, error) {
	alias := cmp.Or(rc.Globals.Site, rc.Config.DefaultSite)
	if alias == "" {
		return nil, fmt.Errorf("no site specified: use --site or set default_site in config")
	}
	return rc.Registry.Get(alias)
}

// ExecWP executes a wp-cli command on a site and returns the result. It sends
// nothing when the site's host would change one of the command's values.
// Verbose and dry-run output hide ValueArg values.
func (rc *RunContext) ExecWP(ctx context.Context, site *registry.Site, cmd *wpcli.Command) (internalssh.ExecResult, error) {
	wpCmd, err := adapter.BuildCommand(site, cmd)
	if err != nil {
		return internalssh.ExecResult{}, err
	}
	return rc.exec(ctx, site, wpCmd, cmd.Display(site.WPPath))
}

// ExecScript executes a shell script in a site's WordPress path and returns the
// result. The script must print something: an empty answer is an error, because
// a script that never ran looks the same.
func (rc *RunContext) ExecScript(ctx context.Context, site *registry.Site, script string) (internalssh.ExecResult, error) {
	a := adapter.ForSite(site)
	remoteCmd := adapter.ScriptCommand(site)
	shown := fmt.Sprintf("%s <<'WPGO_SCRIPT'\n%s\nWPGO_SCRIPT", remoteCmd, script)
	if rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[adapter: %s] %s\n", a.Name(), shown)
	}
	if rc.Globals.DryRun {
		fmt.Fprintf(rc.Stderr, "[dry-run] %s\n", shown)
		return internalssh.ExecResult{}, nil
	}
	// bash reads a { } block to its end before it runs any of it, so a script
	// that arrives in part runs nothing. The block's own stdin is empty, so that
	// no command in it can read the rest of the script.
	result, err := a.ExecStdin(ctx, rc.SSHClient, site, remoteCmd, strings.NewReader("{\n"+script+"\n} </dev/null\n"))
	if err == nil && result.ExitCode == 0 && strings.TrimSpace(result.Stdout) == "" {
		err = fmt.Errorf("the script gave no answer, so it may not have run: %q", strings.TrimSpace(result.Stderr))
	}
	return result, err
}

// exec runs remoteCmd on a site. Verbose and dry-run output print shown.
func (rc *RunContext) exec(ctx context.Context, site *registry.Site, remoteCmd, shown string) (internalssh.ExecResult, error) {
	a := adapter.ForSite(site)
	if rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[adapter: %s] %s\n", a.Name(), shown)
	}
	if rc.Globals.DryRun {
		fmt.Fprintf(rc.Stderr, "[dry-run] %s\n", shown)
		return internalssh.ExecResult{}, nil
	}
	return a.Exec(ctx, rc.SSHClient, site, remoteCmd)
}

// ExecWPStream executes a wp-cli command on a site and copies its stdout to
// stdout as it arrives. In dry-run mode it prints the command and writes
// nothing.
func (rc *RunContext) ExecWPStream(ctx context.Context, site *registry.Site, wpCmd string, stdout io.Writer) (internalssh.ExecResult, error) {
	a := adapter.ForSite(site)
	if rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[adapter: %s] %s\n", a.Name(), wpCmd)
	}
	if rc.Globals.DryRun {
		fmt.Fprintf(rc.Stderr, "[dry-run] %s\n", wpCmd)
		return internalssh.ExecResult{}, nil
	}
	return a.ExecStream(ctx, rc.SSHClient, site, wpCmd, stdout)
}

// ExecWPStdin executes a wp-cli command on a site with stdin streamed to it.
// In dry-run mode it prints the command and reads nothing.
func (rc *RunContext) ExecWPStdin(ctx context.Context, site *registry.Site, wpCmd string, stdin io.Reader) (internalssh.ExecResult, error) {
	a := adapter.ForSite(site)
	if rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[adapter: %s] %s\n", a.Name(), wpCmd)
	}
	if rc.Globals.DryRun {
		fmt.Fprintf(rc.Stderr, "[dry-run] %s\n", wpCmd)
		return internalssh.ExecResult{}, nil
	}
	return a.ExecStdin(ctx, rc.SSHClient, site, wpCmd, stdin)
}

// siteCacheKey identifies a command's result on the installation that site points
// at now, so that a site moved to another host, login or path gets no result
// of the old one.
func siteCacheKey(site *registry.Site, commandCacheKey string) string {
	target := fmt.Sprintf("%q %q@%q:%d %q", site.Alias, site.User, site.Hostname, site.Port, site.WPPath)
	return cache.MakeCacheKey(target, commandCacheKey)
}

// CacheGet checks the cache for a stored result. Returns the cached data
// string or empty string on miss. Handles nil cache gracefully.
func (rc *RunContext) CacheGet(site *registry.Site, commandCacheKey string) string {
	if rc.Cache == nil {
		return ""
	}
	entry, err := rc.Cache.Get(site.Alias, siteCacheKey(site, commandCacheKey))
	if err != nil || entry == nil {
		return ""
	}
	// The cache ends an entry after the lifetime it was stored with. The
	// configured one may have become shorter since then.
	if time.Since(entry.FetchedAt) >= cacheTTL(rc.Config.CacheTTLs, entry.Category) {
		return ""
	}
	if rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[cache hit] %s\n", entry.Command)
	}
	return entry.Data
}

// CacheSet stores a result for as long as the config's cache_ttls gives its
// category. Handles nil cache gracefully.
func (rc *RunContext) CacheSet(site *registry.Site, commandCacheKey, command, data, category string) {
	if rc.Cache == nil {
		return
	}
	entry := &cache.CacheEntry{
		SiteAlias:  site.Alias,
		CacheKey:   siteCacheKey(site, commandCacheKey),
		Command:    command,
		Data:       data,
		FetchedAt:  time.Now(),
		TTLSeconds: int(cacheTTL(rc.Config.CacheTTLs, category).Seconds()),
		Category:   category,
	}
	if err := rc.Cache.Set(entry); err != nil && rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[cache] store error: %v\n", err)
	}
}

func cacheTTL(ttls config.CacheTTLConfig, category string) time.Duration {
	switch category {
	case cache.CategoryPlugins:
		return ttls.Plugins
	case cache.CategoryThemes:
		return ttls.Themes
	case cache.CategoryCore:
		return ttls.Core
	case cache.CategoryUsers:
		return ttls.Users
	default:
		return 0
	}
}

// CacheInvalidate invalidates cache entries for a site. Handles nil cache.
// With --no-cache it still does so, because a later command without that flag
// would answer from an outdated entry.
func (rc *RunContext) CacheInvalidate(siteAlias string, categories []string) {
	if path := config.DefaultPaths().CacheDB(); rc.Globals.NoCache && !rc.Globals.DryRun && rc.Cache == nil && fileExists(path) {
		c, err := cache.New(path)
		if err != nil {
			fmt.Fprintf(rc.Stderr, "warning: stored results of %s may be outdated: %v\n", siteAlias, err)
			return
		}
		defer c.Close()
		if err := c.Invalidate(siteAlias, categories); err != nil {
			fmt.Fprintf(rc.Stderr, "warning: stored results of %s may be outdated: %v\n", siteAlias, err)
		}
		return
	}
	if rc.Cache == nil {
		return
	}
	if err := rc.Cache.Invalidate(siteAlias, categories); err != nil && rc.Globals.Verbose {
		fmt.Fprintf(rc.Stderr, "[cache] invalidate error: %v\n", err)
	}
}
