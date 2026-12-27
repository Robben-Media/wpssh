package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

// valueCase is a command whose value argument comes from the user, and the
// wp command line it must send, with %s where the escaped value goes.
type valueCase struct {
	name string
	run  func(g *Globals, value string) error
	sent string
}

var valueCases = []valueCase{
	{
		"post meta update",
		func(g *Globals, v string) error { return (&PostMetaUpdateCmd{ID: 1, Key: "k", Value: v}).Run(g) },
		"post meta update '1' 'k' %s",
	},
	{
		"user meta update",
		func(g *Globals, v string) error {
			return (&UserMetaUpdateCmd{User: "admin", Key: "k", Value: v}).Run(g)
		},
		"user meta update 'admin' 'k' %s",
	},
	{
		"option update",
		func(g *Globals, v string) error { return (&OptionUpdateCmd{Key: "k", Value: v}).Run(g) },
		"option update 'k' %s",
	},
	{
		"option add",
		func(g *Globals, v string) error { return (&OptionAddCmd{Key: "k", Value: v}).Run(g) },
		"option add 'k' %s",
	},
	{
		"config set",
		func(g *Globals, v string) error { return (&ConfigSetCmd{Name: "K", Value: v}).Run(g) },
		"config set 'K' %s",
	},
	{
		"cache set with group",
		func(g *Globals, v string) error { return (&CacheSetCmd{Key: "k", Value: v, Group: "g"}).Run(g) },
		"cache set 'k' %s 'g'",
	},
	{
		"transient set",
		func(g *Globals, v string) error {
			return (&TransientSetCmd{Key: "k", Value: v, Expiration: 60}).Run(g)
		},
		"transient set 'k' %s '60'",
	},
}

// sentWP runs vc and returns the wp command lines the server received.
func sentWP(t *testing.T, host string, vc valueCase, value string) ([]string, error) {
	t.Helper()
	execs := sshSite(t, host)
	noRateLimit(t)
	err := vc.run(&Globals{Site: "site", NoCache: true}, value)
	got := execs()
	sent := make([]string, 0, len(got))
	for _, e := range got {
		_, line, ok := strings.Cut(e.command, " && wp ")
		if !ok {
			t.Fatalf("server got %q, want cd ... && wp ...", e.command)
		}
		sent = append(sent, line)
	}
	return sent, err
}

// noRateLimit lifts the default wait between commands to the site sshSite
// serves, so many cases run quickly.
func noRateLimit(t *testing.T) {
	t.Helper()
	home := os.Getenv("HOME")
	sshConfig, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := strings.Cut(string(sshConfig), "Port ")
	port, _, _ = strings.Cut(port, "\n")
	cfg := `{"rate_limits":{"127.0.0.1:` + port + `":{"delay":0,"max_conns":3}}}`
	if err := os.WriteFile(filepath.Join(home, ".config", "wpgo", "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestValuesTheGatewayWouldChange checks the exact command a standard host
// gets for values that need escaping, and that WP Engine, whose gateway drops
// the quoting, gets nothing and the error names what works.
func TestValuesTheGatewayWouldChange(t *testing.T) {
	values := map[string]string{
		"a b c":        `'a b c'`,
		`it's "q"`:     `'it'\''s "q"'`,
		"a;b":          `'a;b'`,
		"$(a)":         `'$(a)'`,
		"two\nlines":   "'two\nlines'",
		"":             `''`,
		"'a b' quoted": `''\''a b'\'' quoted'`,
	}
	for _, vc := range valueCases {
		for value, escaped := range values {
			t.Run("standard/"+vc.name+"/"+value, func(t *testing.T) {
				sent, err := sentWP(t, "standard", vc, value)
				if err != nil {
					t.Fatal(err)
				}
				if want := []string{fmt.Sprintf(vc.sent, escaped)}; !slices.Equal(sent, want) {
					t.Fatalf("sent %q, want %q", sent, want)
				}
			})
			t.Run("wpengine/"+vc.name+"/"+value, func(t *testing.T) {
				sent, err := sentWP(t, "wpengine", vc, value)
				if len(sent) != 0 {
					t.Fatalf("sent %q, want nothing", sent)
				}
				if err == nil {
					t.Fatal("no error")
				}
				for _, want := range []string{"WP Engine", "wp eval-file -", "base64"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
				}
				if value != "" && strings.Contains(err.Error(), value) {
					t.Errorf("error %q shows the value", err)
				}
			})
		}
	}
}

// TestValuesThatLookLikeOptionsAreRefused checks no host is sent a value that
// starts with "--".
func TestValuesThatLookLikeOptionsAreRefused(t *testing.T) {
	for _, host := range []string{"standard", "wpengine"} {
		for _, vc := range valueCases {
			for _, value := range []string{"--", "--quiet", "--name=value", "-- two words"} {
				t.Run(host+"/"+vc.name+"/"+value, func(t *testing.T) {
					sent, err := sentWP(t, host, vc, value)
					if len(sent) != 0 {
						t.Fatalf("sent %q, want nothing", sent)
					}
					if err == nil {
						t.Fatal("no error")
					}
					for _, want := range []string{"option", "wp eval-file -", "base64"} {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("error %q lacks %q", err, want)
						}
					}
				})
			}
		}
	}
}

// TestPlainValuesReachBothHosts checks values the gateway keeps whole are sent
// alike to both kinds of host.
func TestPlainValuesReachBothHosts(t *testing.T) {
	for _, host := range []string{"standard", "wpengine"} {
		for _, vc := range valueCases {
			for _, value := range []string{"simple", "-5", "-", "-a", "a--b", "https://example.com/a-b_c#d,e=f+g@h%20i", "café"} {
				t.Run(host+"/"+vc.name+"/"+value, func(t *testing.T) {
					sent, err := sentWP(t, host, vc, value)
					if err != nil {
						t.Fatal(err)
					}
					if want := []string{fmt.Sprintf(vc.sent, "'"+value+"'")}; !slices.Equal(sent, want) {
						t.Fatalf("sent %q, want %q", sent, want)
					}
				})
			}
		}
	}
}

// TestOutputHidesValues checks dry-run and verbose output show a value's
// length and never the value.
func TestOutputHidesValues(t *testing.T) {
	const secret = "value-not-for-output"
	for _, vc := range valueCases {
		for _, host := range []string{"standard", "wpengine"} {
			for _, dryRun := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/dry-run=%t", vc.name, host, dryRun), func(t *testing.T) {
					sshSite(t, host)
					noRateLimit(t)
					out, err := captureStderr(t, func() error {
						return vc.run(&Globals{Site: "site", NoCache: true, DryRun: dryRun, Verbose: true}, secret)
					})
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(out, secret) || !strings.Contains(out, "<value, 20 bytes>") {
						t.Fatalf("output %q, want the value hidden", out)
					}
				})
			}
		}
	}
}

// captureStderr runs f with os.Stderr redirected and returns what it wrote.
func captureStderr(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r := os.Stderr
	file, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	os.Stderr = file
	defer func() { os.Stderr = r }()
	runErr := f()
	out, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(out), runErr
}

// slotSkip lists commands that talk to no site or prompt, and raw, whose
// arguments are a wp command line that checkRawArgs checks.
var slotSkip = []string{"help", "setup", "version", "sites", "raw"}

// TestEveryCommandEscapesOrRefusesItsValues fills one string argument or flag
// of each site command at a time with a value holding a space. A standard
// host must be sent it in one quoted piece, and WP Engine must refuse it. Both
// must refuse an argument that starts with "--".
func TestEveryCommandEscapesOrRefusesItsValues(t *testing.T) {
	parser, err := kong.New(&CLI{}, slotOptions...)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, leaf := range parser.Model.Leaves(false) {
		path := strings.TrimPrefix(leaf.FullPath(), "wpgo ")
		if slices.Contains(slotSkip, strings.Fields(path)[0]) {
			continue
		}
		for slot := 0; ; slot++ {
			argv, name := slotArgv(leaf, slot, "sentinel x")
			if name == "" {
				break
			}
			// Parse resets the bound values. Reuse the command model only for
			// this slot, whose cases all supply the same flags and arguments.
			var cli CLI
			p, err := kong.New(&cli, slotOptions...)
			if err != nil {
				t.Fatal(err)
			}
			dryRunCLI := func(host string, args []string) (string, error) {
				t.Helper()
				fakeSite(t, host)
				ctx, err := p.Parse(append([]string{"--site=site", "--no-cache", "--yes", "--dry-run"}, args...))
				if err != nil {
					t.Fatalf("parse %q: %v", args, err)
				}
				return captureStderr(t, func() error { return ctx.Run(&cli.Globals) })
			}
			out, _ := dryRunCLI("standard", argv)
			out, _, _ = strings.Cut(out, " > ") // A local dump path follows.
			shown, hidden := strings.Contains(out, "sentinel"), strings.Contains(out, "<value, ")
			if !shown && !hidden {
				continue // The value stays on this machine.
			}
			checked++
			if shown && !strings.Contains(out, "sentinel x'") {
				t.Errorf("%s %s is sent unquoted: %s", path, name, out)
			}
			out, err = dryRunCLI("wpengine", argv)
			if err == nil || !strings.Contains(err.Error(), "wp eval-file -") {
				t.Errorf("%s %s is not refused on WP Engine: err %v, output %s", path, name, err, out)
			}
			argv, _ = slotArgv(leaf, slot, "--sentinel")
			for _, host := range []string{"standard", "wpengine"} {
				out, err := dryRunCLI(host, argv)
				if strings.HasPrefix(name, "--") {
					// wp reads --flag=value as one word.
					if !strings.Contains(out, "='--sentinel'") {
						t.Errorf("%s %s is not sent on %s: err %v, output %s", path, name, host, err, out)
					}
					continue
				}
				// wp db query has an earlier check with its own message.
				if err == nil || strings.Contains(out, "[dry-run]") ||
					!strings.Contains(err.Error(), "as an option") && !strings.Contains(err.Error(), "refusing `wp db query` flag --sentinel") {
					t.Errorf("%s %s takes an option on %s: err %v, output %s", path, name, host, err, out)
				}
			}
		}
	}
	if checked < 50 {
		t.Errorf("checked %d values, want every command's", checked)
	}
}

var slotOptions = []kong.Option{
	kong.Name("wpgo"),
	kong.Exit(func(int) {}),
	kong.Vars{"version": "test", "commit": "", "date": ""},
}

// slotArgv returns argv for leaf with value in its slot-th string flag or
// argument and plain values elsewhere, and that slot's name, which starts with
// "--" for a flag and is empty when leaf has no such slot.
func slotArgv(leaf *kong.Node, slot int, value string) (argv []string, name string) {
	argv = strings.Fields(strings.TrimPrefix(leaf.FullPath(), "wpgo "))
	seen := 0
	fill := func(v *kong.Value, prefix string) {
		val := "1"
		typ := v.Target.Type()
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		switch kind := typ.Kind(); {
		case v.Enum != "":
			val = strings.Split(v.Enum, ",")[0]
		case kind == reflect.String || kind == reflect.Slice:
			val = "simple"
			if seen == slot {
				val, name = value, strings.TrimSuffix(prefix, "=")
				if name == "" {
					name = v.Name
				}
			}
			seen++
		case kind == reflect.Bool:
			return
		}
		argv = append(argv, prefix+val)
	}
	for _, f := range leaf.Flags {
		if !f.Hidden && f.Name != "help" {
			fill(f.Value, "--"+f.Name+"=")
		}
	}
	argv = append(argv, "--")
	for _, a := range leaf.Positional {
		fill(a, "")
	}
	return argv, name
}
