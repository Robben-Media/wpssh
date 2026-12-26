package cmd

import (
	"fmt"
	"os"
)

// stdout is where commands print their results. The first write that fails
// makes the command fail, see Globals.AfterRun, so callers need not check each
// print.
var stdout = &output{}

type output struct{ err error }

func (o *output) Write(p []byte) (int, error) {
	n, err := os.Stdout.Write(p)
	if err != nil && o.err == nil {
		o.err = err
	}
	return n, err
}

// AfterRun fails a command whose output was not delivered. The command itself
// already ran, so a change it made on the site stands.
func (g *Globals) AfterRun() error {
	err := stdout.err
	stdout.err = nil
	if err != nil {
		return fmt.Errorf("the command ran, but its output is incomplete: %w", err)
	}
	return nil
}
