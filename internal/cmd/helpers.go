package cmd

import (
	"context"
	"fmt"

	"github.com/builtbyrobben/wpssh/internal/wpcli"
)

// execPassthrough runs cmd and prints its stdout directly. Callers add every
// required positional argument, even an empty one, and add an optional one
// only when it was given. Verbose and dry-run output redact ValueArg values.
func execPassthrough(g *Globals, cmd *wpcli.Command) error {
	rc, err := NewRunContext(g)
	if err != nil {
		return err
	}
	defer rc.Close()

	site, err := rc.ResolveSite()
	if err != nil {
		return err
	}

	result, err := rc.ExecWP(context.Background(), site, cmd)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("wp %s: %s", cmd.Name(), result.Stderr)
	}
	fmt.Fprint(rc.Stdout, result.Stdout)
	return nil
}

// execBoolCheck runs one of the wp-cli checks in checkWords and prints its
// answer as a sentence.
func execBoolCheck(g *Globals, group, subCmd wpcli.Word, target, label string) error {
	return runCheck(g, wpcli.New(group, subCmd).Arg(target), subCmd, label+" "+target)
}

// runCheck runs cmd, a wp-cli check that answers with its exit status, and
// prints the answer about subject. A dry run gets no answer and prints none.
func runCheck(g *Globals, cmd *wpcli.Command, check wpcli.Word, subject string) error {
	rc, err := NewRunContext(g)
	if err != nil {
		return err
	}
	defer rc.Close()

	site, err := rc.ResolveSite()
	if err != nil {
		return err
	}

	result, err := rc.ExecWP(context.Background(), site, cmd)
	if err != nil || g.DryRun {
		return err
	}

	words := checkWords[check]
	answer := words.yes
	if result.ExitCode != 0 {
		answer = words.no
	}
	fmt.Fprintf(rc.Stdout, "%s %s.\n", subject, answer)
	return nil
}

// checkWords says how each check's two answers read after its target.
var checkWords = map[wpcli.Word]struct{ yes, no string }{
	"is-active":    {"is active", "is not active"},
	"is-installed": {"is installed", "is not installed"},
	"exists":       {"exists", "does not exist"},
	"has":          {"is defined", "is not defined"},
}
