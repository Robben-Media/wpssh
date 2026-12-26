package cmd

import (
	"fmt"

	"github.com/alecthomas/kong"

	"github.com/builtbyrobben/wpssh/internal/config"
)

// Globals holds flags that are available to every command.
type Globals struct {
	Site           string   `help:"Target site alias" short:"s" env:"WPGO_SITE"`
	Sites          []string `help:"Multiple target sites (not supported yet: refused, use --site once per site)" sep:","`
	Group          string   `help:"Site group, for sites list (other commands refuse it, use --site once per site)" short:"g"`
	JSON           bool     `help:"Output as JSON" xor:"format"`
	Plain          bool     `help:"Output as plain text" xor:"format"`
	Verbose        bool     `help:"Verbose output" short:"v"`
	DryRun         bool     `help:"Show commands without executing" name:"dry-run"`
	NoCache        bool     `help:"Bypass cache" name:"no-cache"`
	Fields         string   `help:"Comma-separated fields to display"`
	Yes            bool     `help:"Skip confirmation prompts" short:"y"`
	AckDestructive bool     `help:"Acknowledge destructive batch operations" name:"ack-destructive"`
	Concurrency    int      `help:"Max parallel executions in batch mode" default:"1"`

	given map[string]bool // flag name → given, see AfterApply
}

// Values of the saved default_format. The third is "table".
const (
	formatJSON  = "json"
	formatPlain = "plain"
)

// AfterApply notes which flags were given, on the command line or through a
// WPGO_ variable. A script that passes an empty variable gives the flag too.
//
// It also applies the saved output format when no format flag was given. It
// leaves a config that does not load to the commands that need one, so help
// and version keep working.
func (g *Globals) AfterApply(ctx *kong.Context) error {
	g.given = map[string]bool{}
	for _, f := range ctx.Flags() {
		g.given[f.Name] = f.Set
	}

	if g.JSON || g.Plain {
		return nil
	}
	cfg, err := config.Load(config.DefaultPaths().ConfigFile())
	if err != nil {
		return nil
	}
	g.JSON = cfg.DefaultFormat == formatJSON
	g.Plain = cfg.DefaultFormat == formatPlain
	return nil
}

// checkNoBatch refuses --sites and --group. A command that ignored them would
// act on something the caller did not select.
func (g *Globals) checkNoBatch() error {
	if len(g.Sites) > 0 || g.Group != "" || g.given["sites"] || g.given["group"] {
		return fmt.Errorf("nothing was run: this command does not support --sites or --group. Run it once per site")
	}
	return nil
}

// checkOneSite refuses a selection other than one named site or none, which
// means the default site.
func (g *Globals) checkOneSite() error {
	if err := g.checkNoBatch(); err != nil {
		return fmt.Errorf("%w with --site", err)
	}
	if g.Site == "" && g.given["site"] {
		return fmt.Errorf("nothing was run: --site (or WPGO_SITE) is empty. Name the site, or leave it out to use the default site")
	}
	return nil
}
