package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/builtbyrobben/wpssh/internal/cache"
	"github.com/builtbyrobben/wpssh/internal/scripts"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
	"github.com/builtbyrobben/wpssh/internal/wpcli"
)

// HealthCmd runs a full site health check via the embedded health-check.sh script.
type HealthCmd struct{}

func (c *HealthCmd) Run(g *Globals) error {
	return runScript(g, scripts.ScriptHealthCheck, nil, func(output string, globals *Globals) error {
		if globals.JSON {
			fmt.Fprintln(stdout, output)
			return nil
		}
		return formatHealthOutput(output)
	})
}

// BackupCmd creates a named database backup by streaming the dump to this
// machine. Nothing is written on the server.
type BackupCmd struct {
	Description string `arg:"" optional:"" help:"Backup description" default:"Manual"`
}

func (c *BackupCmd) Run(g *Globals) error {
	rc, err := NewRunContext(g)
	if err != nil {
		return err
	}
	defer rc.Close()
	site, err := rc.ResolveSite()
	if err != nil {
		return err
	}
	path, err := defaultDumpPath(site.Alias, c.Description, time.Now())
	if err != nil {
		return err
	}
	dump, err := exportToLocal(context.Background(), rc, site, path)
	if err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}
	return printDump(rc, "Backup saved:", dump)
}

// StatusCmd shows a quick site status (from cache or live).
type StatusCmd struct{}

func (c *StatusCmd) Run(g *Globals) error {
	return runScript(g, scripts.ScriptHealthCheck, nil, func(output string, globals *Globals) error {
		if globals.JSON {
			fmt.Fprintln(stdout, output)
			return nil
		}
		return formatStatusOutput(output)
	})
}

// statusFailed marks a step or site that failed in a command's output.
const statusFailed = "failed"

// UpdateAllCmd updates core, all plugins, and all themes, then clears cache.
// It runs every step, then returns an error if any of them failed.
type UpdateAllCmd struct{}

// updateStep is the outcome of one step of update-all, as its JSON shows it.
type updateStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func (c *UpdateAllCmd) Run(g *Globals) error {
	// In JSON mode stdout holds the result only. A dry run has no progress.
	var progress io.Writer = stdout
	if g.JSON {
		progress = os.Stderr
	}
	if !g.Yes {
		fmt.Fprintln(progress, "This will update WordPress core, all plugins, and all themes.")
		fmt.Fprintln(progress, "Use --yes to confirm.")
		return fmt.Errorf("confirmation required: pass --yes to proceed")
	}
	if g.DryRun {
		progress = io.Discard
	}

	rc, err := NewRunContext(g)
	if err != nil {
		return err
	}
	defer rc.Close()

	site, err := rc.ResolveSite()
	if err != nil {
		return err
	}
	script, err := scripts.GetScript(scripts.ScriptCacheClear)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	var steps []updateStep
	var failed []string
	done := func(name string, result internalssh.ExecResult, err error) {
		if err == nil && result.ExitCode != 0 {
			err = fmt.Errorf("exit %d: %s", result.ExitCode, strings.TrimSpace(result.Stderr))
		}
		if err != nil {
			failed = append(failed, name)
			steps = append(steps, updateStep{Step: name, Status: statusFailed, Error: err.Error()})
			fmt.Fprintf(progress, "  FAILED: %v\n", err)
			return
		}
		steps = append(steps, updateStep{Step: name, Status: "ok"})
		fmt.Fprintf(progress, "  OK (%s)\n", result.Duration.Round(time.Millisecond))
	}

	for _, update := range []struct {
		name string
		cmd  *wpcli.Command
	}{
		{"core", wpcli.New("core", "update")},
		{"plugins", wpcli.New("plugin", "update").BoolFlag("all")},
		{"themes", wpcli.New("theme", "update").BoolFlag("all")},
	} {
		fmt.Fprintf(progress, "Updating %s...\n", update.name)
		result, err := rc.ExecWP(ctx, site, update.cmd)
		done(update.name, result, err)
	}
	// A failed step may still have updated something.
	rc.CacheInvalidate(site.Alias, []string{cache.CategoryCore, cache.CategoryPlugins, cache.CategoryThemes, cache.CategorySnapshot})

	fmt.Fprintln(progress, "Clearing cache...")
	result, err := rc.ExecScript(ctx, site, fmt.Sprintf("bash -s <<'WPGO_SCRIPT'\n%s\nWPGO_SCRIPT", script))
	if g.DryRun {
		return err
	}
	var cleared []cacheStep
	if err == nil && result.ExitCode == 0 {
		cleared, err = cacheSteps(extractJSON(result.Stdout))
	}
	done("cache", result, err)
	for _, step := range cleared {
		if step.Status == "skipped" {
			fmt.Fprintf(progress, "  SKIPPED: %s\n", step.Step)
		}
	}

	if g.JSON {
		status := "ok"
		if len(failed) > 0 {
			status = statusFailed
		}
		if err := rc.Formatter.Format(map[string]any{"status": status, "steps": steps}); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("update-all failed for: %s (see the output above)", strings.Join(failed, ", "))
	}
	fmt.Fprintln(progress, "Update complete.")
	return nil
}

// ClearCacheCmd clears all caches via the embedded cache-clear.sh script.
type ClearCacheCmd struct{}

func (c *ClearCacheCmd) Run(g *Globals) error {
	return runScript(g, scripts.ScriptCacheClear, nil, func(output string, globals *Globals) error {
		steps, err := cacheSteps(output)
		if globals.JSON {
			fmt.Fprintln(stdout, output)
			return err
		}
		for _, step := range steps {
			fmt.Fprintf(stdout, "  %-25s %s\n", step.Step, strings.ToUpper(step.Status))
		}
		return err
	})
}

// cacheStep is one step in the report of cache-clear.sh.
type cacheStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}

// cacheSteps returns the steps that cache-clear.sh reported in output, and an
// error unless output is such a report and says that every step succeeded or
// was not needed.
func cacheSteps(output string) ([]cacheStep, error) {
	var report struct {
		Status string      `json:"status"`
		Steps  []cacheStep `json:"steps"`
	}
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		return nil, fmt.Errorf("cache clear returned no result: %q", output)
	}
	var failed []string
	for _, step := range report.Steps {
		if step.Status != "ok" && step.Status != "skipped" {
			failed = append(failed, step.Step)
		}
	}
	if len(failed) > 0 {
		return report.Steps, fmt.Errorf("cache clear failed for: %s", strings.Join(failed, ", "))
	}
	if report.Status != "ok" || len(report.Steps) == 0 {
		return report.Steps, fmt.Errorf("cache clear reported no success: %q", output)
	}
	return report.Steps, nil
}

// runScript executes an embedded script on the target site via RunContext
// and passes output to a formatter function. A dry run has no output to pass.
func runScript(g *Globals, scriptName string, args []string, format func(string, *Globals) error) error {
	rc, err := NewRunContext(g)
	if err != nil {
		return err
	}
	defer rc.Close()

	site, err := rc.ResolveSite()
	if err != nil {
		return err
	}

	script, err := scripts.GetScript(scriptName)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Build the command to execute the script via heredoc with optional args.
	var cmd string
	if len(args) > 0 {
		quotedArgs := make([]string, len(args))
		for i, arg := range args {
			quotedArgs[i] = shellQuote(arg)
		}
		cmd = fmt.Sprintf("bash -s -- %s <<'WPGO_SCRIPT'\n%s\nWPGO_SCRIPT", strings.Join(quotedArgs, " "), script)
	} else {
		cmd = fmt.Sprintf("bash -s <<'WPGO_SCRIPT'\n%s\nWPGO_SCRIPT", script)
	}

	result, err := rc.ExecScript(ctx, site, cmd)
	if err != nil {
		return fmt.Errorf("execute script: %w", err)
	}
	if g.DryRun {
		return nil
	}

	if g.Verbose && result.Stderr != "" {
		fmt.Fprintf(os.Stderr, "stderr: %s\n", result.Stderr)
	}

	// Extract JSON from output (wp-cli may prepend warnings).
	output := extractJSON(result.Stdout)

	if result.ExitCode != 0 {
		if output != "" {
			fmt.Fprintln(stdout, output)
		}
		return fmt.Errorf("%s exited %d: %s", scriptName, result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return format(output, g)
}

// extractJSON finds the first JSON object in the output string.
// wp-cli may output warnings before the JSON.
func extractJSON(s string) string {
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// shellQuote wraps a string in single quotes for shell safety.
func shellQuote(s string) string {
	result := "'"
	for _, c := range s {
		if c == '\'' {
			result += "'\\''"
		} else {
			result += string(c)
		}
	}
	result += "'"
	return result
}

// remoteCount is a count from health-check.sh, which is null when the site
// gave none.
type remoteCount struct{ n *int }

func (c *remoteCount) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &c.n) }

func (c remoteCount) String() string {
	if c.n == nil {
		return "unknown"
	}
	return strconv.Itoa(*c.n)
}

// formatHealthOutput displays health check results as a human-readable table.
func formatHealthOutput(output string) error {
	var h struct {
		CoreVersion   string      `json:"core_version"`
		PluginCount   remoteCount `json:"plugin_count"`
		PluginUpdates remoteCount `json:"plugin_updates_available"`
		ThemeCount    remoteCount `json:"theme_count"`
		ActiveTheme   string      `json:"active_theme"`
		DBSize        string      `json:"db_size"`
		DBTableCount  remoteCount `json:"db_table_count"`
		AdminCount    remoteCount `json:"admin_count"`
		CronStatus    string      `json:"cron_status"`
		SiteURL       string      `json:"site_url"`
		HomeURL       string      `json:"home_url"`
		PHPVersion    string      `json:"php_version"`
		DiskUsage     string      `json:"disk_usage"`
	}
	if err := json.Unmarshal([]byte(output), &h); err != nil {
		fmt.Fprintln(stdout, output)
		return nil
	}

	fmt.Fprintln(stdout, "=== Site Health Check ===")
	fmt.Fprintf(stdout, "  WordPress:     %s\n", h.CoreVersion)
	fmt.Fprintf(stdout, "  PHP:           %s\n", h.PHPVersion)
	fmt.Fprintf(stdout, "  Site URL:      %s\n", h.SiteURL)
	fmt.Fprintf(stdout, "  Home URL:      %s\n", h.HomeURL)
	fmt.Fprintf(stdout, "  Plugins:       %s installed, %s updates available\n", h.PluginCount, h.PluginUpdates)
	fmt.Fprintf(stdout, "  Themes:        %s installed, active: %s\n", h.ThemeCount, h.ActiveTheme)
	fmt.Fprintf(stdout, "  Database:      %s (%s tables)\n", h.DBSize, h.DBTableCount)
	fmt.Fprintf(stdout, "  Admin users:   %s\n", h.AdminCount)
	fmt.Fprintf(stdout, "  Cron:          %s\n", h.CronStatus)
	fmt.Fprintf(stdout, "  Disk usage:    %s\n", h.DiskUsage)

	return nil
}

// formatStatusOutput displays a compact status overview.
func formatStatusOutput(output string) error {
	var h struct {
		CoreVersion   string      `json:"core_version"`
		PluginCount   remoteCount `json:"plugin_count"`
		PluginUpdates remoteCount `json:"plugin_updates_available"`
		ThemeCount    remoteCount `json:"theme_count"`
		DBSize        string      `json:"db_size"`
		PHPVersion    string      `json:"php_version"`
		SiteURL       string      `json:"site_url"`
	}
	if err := json.Unmarshal([]byte(output), &h); err != nil {
		fmt.Fprintln(stdout, output)
		return nil
	}

	fmt.Fprintf(stdout, "WP %s | PHP %s | %s plugins", h.CoreVersion, h.PHPVersion, h.PluginCount)
	if h.PluginUpdates.n == nil || *h.PluginUpdates.n > 0 {
		fmt.Fprintf(stdout, " (%s updates)", h.PluginUpdates)
	}
	fmt.Fprintf(stdout, " | %s themes | DB %s\n", h.ThemeCount, h.DBSize)
	fmt.Fprintf(stdout, "%s\n", h.SiteURL)

	return nil
}
