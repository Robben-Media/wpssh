package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
)

// VersionCmd prints the wpgo version.
type VersionCmd struct {
	Version string `hidden:"" default:"${version}"`
	Commit  string `hidden:"" default:"${commit}"`
	Date    string `hidden:"" default:"${date}"`
}

func (c *VersionCmd) Run(globals *Globals) error {
	if globals.JSON {
		out := map[string]string{
			"version": c.Version,
			"commit":  c.Commit,
			"date":    c.Date,
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	if globals.Plain {
		fmt.Fprintln(stdout, strings.Join([]string{c.Version, c.Commit, c.Date}, "\t"))
		return nil
	}

	fmt.Fprintf(stdout, "wpgo %s", c.Version)
	if c.Commit != "" {
		fmt.Fprintf(stdout, " (%s", c.Commit)
		if c.Date != "" {
			fmt.Fprintf(stdout, " %s", c.Date)
		}
		fmt.Fprintf(stdout, ")")
	}
	fmt.Fprintln(stdout)
	return nil
}
