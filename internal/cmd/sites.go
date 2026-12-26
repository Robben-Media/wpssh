package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/builtbyrobben/wpssh/internal/adapter"
	"github.com/builtbyrobben/wpssh/internal/config"
	"github.com/builtbyrobben/wpssh/internal/outfmt"
	"github.com/builtbyrobben/wpssh/internal/registry"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
)

type SitesCmd struct {
	List   SitesListCmd   `cmd:"" help:"List all registered sites"`
	Show   SitesShowCmd   `cmd:"" help:"Show site details"`
	Groups SitesGroupsCmd `cmd:"" help:"List configured site groups"`
	Add    SitesAddCmd    `cmd:"" help:"Add metadata overlay for a site"`
	Remove SitesRemoveCmd `cmd:"" help:"Remove metadata overlay"`
	Test   SitesTestCmd   `cmd:"" help:"Test SSH connectivity"`
}

// buildRegistry creates a Registry from the default paths.
func buildRegistry(opts registry.RegistryOptions) (*registry.Registry, error) {
	paths := config.DefaultPaths()
	cfg, err := config.Load(paths.ConfigFile())
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	opts.UserGroups = cfg.UserGroups()
	reg, err := registry.NewRegistry(opts)
	if err != nil {
		return nil, fmt.Errorf("build registry: %w", err)
	}
	return reg, nil
}

type SitesListCmd struct{}

func (c *SitesListCmd) Run(globals *Globals) error {
	if len(globals.Sites) > 0 || globals.given["sites"] {
		return fmt.Errorf("sites list does not support --sites. Use --group, or sites show for one site")
	}
	if globals.Group == "" && globals.given["group"] {
		return fmt.Errorf("--group (or WPGO_GROUP) is empty. Name the group, or leave it out to list all sites")
	}
	// JSON exposes canonical hosts and group membership can depend on them.
	reg, err := buildRegistry(registry.RegistryOptions{SkipDNS: !globals.JSON && globals.Group == ""})
	if err != nil {
		return err
	}

	var sites []*registry.Site
	if globals.Group != "" {
		sites = reg.Filter(registry.FilterOptions{Group: globals.Group})
	} else {
		sites = reg.List()
	}

	if globals.JSON {
		return outfmt.NewWithWriter(true, false, globals.Fields, stdout).Format(sites)
	}

	if len(sites) == 0 {
		fmt.Fprintln(stdout, "No sites found.")
		return nil
	}

	// Table output.
	fmt.Fprintf(stdout, "%-20s %-30s %-10s %-12s %s\n", "ALIAS", "HOSTNAME", "PORT", "TYPE", "GROUPS")
	fmt.Fprintf(stdout, "%-20s %-30s %-10s %-12s %s\n", "-----", "--------", "----", "----", "------")
	for _, s := range sites {
		groups := "-"
		if len(s.Groups) > 0 {
			groups = strings.Join(s.Groups, ", ")
		}
		fmt.Fprintf(stdout, "%-20s %-30s %-10d %-12s %s\n", s.Alias, s.Hostname, s.Port, s.HostType, groups)
	}
	fmt.Fprintf(stdout, "\nTotal: %d sites\n", len(sites))
	return nil
}

type SitesShowCmd struct {
	Alias string `arg:"" help:"Site alias to show"`
}

func (c *SitesShowCmd) Run(globals *Globals) error {
	if err := globals.checkNoBatch(); err != nil {
		return err
	}
	reg, err := buildRegistry(registry.RegistryOptions{OnlyAlias: c.Alias})
	if err != nil {
		return err
	}

	site, err := reg.Get(c.Alias)
	if err != nil {
		return err
	}

	if globals.JSON {
		return outfmt.NewWithWriter(true, false, globals.Fields, stdout).Format(site)
	}

	fmt.Fprintf(stdout, "Alias:          %s\n", site.Alias)
	fmt.Fprintf(stdout, "Hostname:       %s\n", site.Hostname)
	fmt.Fprintf(stdout, "Port:           %d\n", site.Port)
	fmt.Fprintf(stdout, "User:           %s\n", site.User)
	fmt.Fprintf(stdout, "Identity File:  %s\n", site.IdentityFile)
	fmt.Fprintf(stdout, "WP Path:        %s\n", site.WPPath)
	fmt.Fprintf(stdout, "Host Type:      %s\n", site.HostType)
	fmt.Fprintf(stdout, "Canonical Host: %s\n", site.CanonicalHost)
	if len(site.Groups) > 0 {
		fmt.Fprintf(stdout, "Groups:         %s\n", strings.Join(site.Groups, ", "))
	}
	if len(site.Tags) > 0 {
		for k, v := range site.Tags {
			fmt.Fprintf(stdout, "Tag [%s]:       %s\n", k, v)
		}
	}
	if site.RateLimit != nil {
		fmt.Fprintf(stdout, "Rate Limit:     delay=%s, max_conns=%d\n", site.RateLimit.Delay, site.RateLimit.MaxConns)
	}
	return nil
}

type SitesGroupsCmd struct{}

func (c *SitesGroupsCmd) Run(globals *Globals) error {
	if err := globals.checkNoBatch(); err != nil {
		return err
	}
	reg, err := buildRegistry(registry.RegistryOptions{})
	if err != nil {
		return err
	}

	names := reg.GroupNames()
	groupCounts := make(map[string]int, len(names))
	for _, name := range names {
		groupCounts[name] = len(reg.Filter(registry.FilterOptions{Group: name}))
	}

	if globals.JSON {
		data, err := json.MarshalIndent(groupCounts, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, string(data))
		return nil
	}

	fmt.Fprintf(stdout, "%-20s %s\n", "GROUP", "SITES")
	fmt.Fprintf(stdout, "%-20s %s\n", "-----", "-----")
	for _, name := range names {
		fmt.Fprintf(stdout, "%-20s %d\n", name, groupCounts[name])
	}
	return nil
}

type SitesAddCmd struct {
	Alias    string `arg:"" help:"Site alias to add metadata for"`
	WPPath   string `help:"WordPress install path" name:"wp-path"`
	HostType string `help:"Host type (standard, wpengine)" name:"host-type"`
	AddGroup string `help:"Add to group" name:"add-group"`
}

func (c *SitesAddCmd) Run(globals *Globals) error {
	if err := globals.checkNoBatch(); err != nil {
		return err
	}
	paths := config.DefaultPaths()
	if !globals.DryRun {
		if err := paths.EnsureDirs(); err != nil {
			return err
		}
		unlock, err := registry.LockMetadata(paths.SitesFiles()...)
		if err != nil {
			return err
		}
		defer unlock()
	}

	// Save to the first file, and to another one that also knows the site, so
	// that the files do not come to disagree.
	var changed []registry.MetadataFile
	for i, path := range paths.SitesFiles() {
		meta, err := registry.LoadMetadata(path)
		if err != nil {
			return err
		}
		overlay, known := meta.Sites[c.Alias]
		if i > 0 && !known {
			continue
		}
		if c.WPPath != "" {
			overlay.WPPath = c.WPPath
		}
		if c.HostType != "" {
			overlay.HostType = c.HostType
		}
		if c.AddGroup != "" && !slices.Contains(overlay.Groups, c.AddGroup) {
			overlay.Groups = append(overlay.Groups, c.AddGroup)
		}
		meta.Sites[c.Alias] = overlay
		changed = append(changed, registry.MetadataFile{Path: path, Metadata: meta})
	}

	if globals.DryRun {
		fmt.Fprintf(os.Stderr, "[dry-run] would update metadata for %s\n", c.Alias)
		return nil
	}
	if err := registry.SaveMetadata(changed...); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Updated metadata for %s\n", c.Alias)
	return nil
}

type SitesRemoveCmd struct {
	Alias string `arg:"" help:"Site alias to remove metadata for"`
}

func (c *SitesRemoveCmd) Run(globals *Globals) error {
	if err := globals.checkNoBatch(); err != nil {
		return err
	}
	files := config.DefaultPaths().SitesFiles()
	if !globals.DryRun {
		unlock, err := registry.LockMetadata(files...)
		if err != nil {
			return err
		}
		defer unlock()
	}

	var changed []registry.MetadataFile
	for _, path := range files {
		meta, err := registry.LoadMetadata(path)
		if err != nil {
			return err
		}
		if _, ok := meta.Sites[c.Alias]; !ok {
			continue
		}
		delete(meta.Sites, c.Alias)
		changed = append(changed, registry.MetadataFile{Path: path, Metadata: meta})
	}

	if len(changed) == 0 {
		fmt.Fprintf(stdout, "No metadata overlay found for %s\n", c.Alias)
		return nil
	}
	if globals.DryRun {
		fmt.Fprintf(os.Stderr, "[dry-run] would remove metadata for %s\n", c.Alias)
		return nil
	}
	if err := registry.SaveMetadata(changed...); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Removed metadata for %s\n", c.Alias)
	return nil
}

type SitesTestCmd struct {
	Alias string `arg:"" optional:"" help:"Site alias to test (or --all)"`
	All   bool   `help:"Test all sites"`
}

func (c *SitesTestCmd) Run(globals *Globals) error {
	if err := globals.checkNoBatch(); err != nil {
		return err
	}
	if c.All == (c.Alias != "") {
		return fmt.Errorf("provide either a site alias or --all")
	}

	paths := config.DefaultPaths()
	cfg, err := config.Load(paths.ConfigFile())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	reg, err := buildRegistry(registry.RegistryOptions{OnlyAlias: c.Alias, SkipDNS: globals.DryRun})
	if err != nil {
		return err
	}
	sites := reg.List()
	if !c.All {
		site, err := reg.Get(c.Alias)
		if err != nil {
			return err
		}
		sites = []*registry.Site{site}
	}
	if globals.DryRun {
		for _, site := range sites {
			fmt.Fprintf(os.Stderr, "[dry-run] would log in to %s: %s@%s:%d\n", site.Alias, site.User, site.Hostname, site.Port)
		}
		return nil
	}

	limits := adapter.HostConfigs(cfg, sites)
	if c.All {
		for host, limit := range limits {
			limit.Delay = max(limit.Delay, testAllDelay)
			limits[host] = limit
		}
	}
	limiter := internalssh.NewRateLimiter(limits)

	results := make([]siteTest, 0, len(sites))
	failed := 0
	for _, site := range sites {
		if c.All {
			fmt.Fprintf(os.Stderr, "Testing %s...\n", site.Alias)
		}
		result := siteTest{Site: site.Alias, Hostname: site.Hostname, Status: "ok"}
		if err := testLogin(limiter, site); err != nil {
			result.Status, result.Error = statusFailed, err.Error()
			failed++
		}
		results = append(results, result)
	}
	if err := outfmt.NewWithWriter(globals.JSON, globals.Plain, globals.Fields, stdout).Format(results); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("SSH login failed for %d of %d sites", failed, len(sites))
	}
	return nil
}

// testAllDelay is the least time between two logins to one host in
// sites test --all, which logs in once for each site there. Quick repeated
// logins can get the caller blocked by the host.
var testAllDelay = 3 * time.Second

// siteTest is the outcome of one login.
type siteTest struct {
	Site     string `json:"site"`
	Hostname string `json:"hostname"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}

// testLogin logs in to site on a new connection, runs a command that does
// nothing and closes the connection.
func testLogin(limiter *internalssh.RateLimiter, site *registry.Site) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := internalssh.NewSSHClient(internalssh.NewPool(limiter, time.Minute))
	defer client.Close()
	result, err := adapter.ForSite(site).Exec(ctx, client, site, "true")
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("logged in, but running a command failed with status %d", result.ExitCode)
	}
	return nil
}
