package cmd

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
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
	return runCheck(g, wpcli.New(group, subCmd).Arg(target), subCmd, target, label+" "+target)
}

// runCheck runs cmd, a wp-cli check that answers with its exit status, and
// prints the answer about subject. A dry run gets no answer and prints none,
// and a command that could not answer is an error.
//
// target is what the check is about, or empty for the site itself, and is in
// the JSON form of the answer.
func runCheck(g *Globals, cmd *wpcli.Command, check wpcli.Word, target, subject string) error {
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
		if !answersNo(cmd.Name(), target, result) {
			return fmt.Errorf("wp %s gave no answer (exit %d): %s", cmd.Name(), result.ExitCode, strings.TrimSpace(result.Stderr))
		}
		answer = words.no
	}
	if g.JSON {
		return rc.Formatter.Format(checkAnswer{Check: cmd.Name(), Target: target, Result: result.ExitCode == 0})
	}
	fmt.Fprintf(rc.Stdout, "%s %s.\n", subject, answer)
	return nil
}

// checkAnswer is the JSON form of a check's answer.
type checkAnswer struct {
	Check  string `json:"check"`
	Target string `json:"target,omitempty"`
	Result bool   `json:"result"`
}

// errorLine matches a line that wp-cli, or a shell whose cd failed, writes to stderr
// when it stops with exit status 1.
var errorLine = regexp.MustCompile(`^(Error:|\S*sh:.*\bcd:)`)

// colorCode matches the codes that wp-cli puts around the label of a message
// when its config asks for color, also without a terminal.
var colorCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// noErrors holds the wp-cli errors that are the answer "no" to a check, as
// whole lines. %s stands for the check's target.
var noErrors = map[string]string{
	"core is-installed": "Error: This does not seem to be a WordPress installation.",
	"role exists":       "Error: Role with ID '%s' does not exist.",
}

// answersNo reports whether a check that did not exit 0 answered "no". Exit
// status 1 means that, unless stderr says why the check itself failed.
func answersNo(name, target string, result internalssh.ExecResult) bool {
	if result.ExitCode != 1 {
		return false
	}
	no := strings.ReplaceAll(noErrors[name], "%s", target)
	for line := range strings.Lines(colorCode.ReplaceAllString(result.Stderr, "")) {
		if line = strings.TrimRight(line, "\r\n"); line != no && errorLine.MatchString(line) {
			return false
		}
	}
	return true
}

// checkWords says how each check's two answers read after its target.
var checkWords = map[wpcli.Word]struct{ yes, no string }{
	"is-active":    {"is active", "is not active"},
	"is-installed": {"is installed", "is not installed"},
	"exists":       {"exists", "does not exist"},
	"has":          {"is defined", "is not defined"},
}

// field is a wp-cli --name=value flag of an update command. value is nil when
// the caller did not give it, and may be empty to clear the field. Its flag has
// the tag env:"-", because a variable left in the environment would change a
// field that the command line does not name.
type field struct {
	name  string
	value *string
}

// withFields adds the given fields to cmd. It fails when there is none,
// because an update without a change would report success and do nothing.
func withFields(cmd *wpcli.Command, fields ...field) (*wpcli.Command, error) {
	names := make([]string, len(fields))
	given := false
	for i, f := range fields {
		names[i] = "--" + f.name
		if f.value != nil {
			cmd.Flag(f.name, *f.value)
			given = true
		}
	}
	if !given {
		return nil, fmt.Errorf("nothing was run: give at least one field to change: %s", strings.Join(names, ", "))
	}
	return cmd, nil
}
