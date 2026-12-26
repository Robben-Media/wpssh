package cmd

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// shellSite is an sshSite whose server runs each command in bash, starting in
// the login directory, with a stand-in `wp` that succeeds and logs the
// directory it ran in. calls returns that log, one "directory: arguments" line
// per run. env adds variables to the server's shell.
func shellSite(t *testing.T, env ...string) (login string, calls func() string) {
	t.Helper()
	login = t.TempDir()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	wp := "#!/bin/bash\necho \"$PWD: $*\" >> " + log + "\ncase \"$*\" in\n*count*) echo 0;;\n*json*) echo '[]';;\n*) echo ok;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "wp"), []byte(wp), 0o700); err != nil {
		t.Fatal(err)
	}
	sshSiteReplying(t, "standard", func(command string) (string, uint32) {
		c := exec.Command("bash", "-c", command)
		c.Dir = login
		c.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + login}
		c.Env = append(c.Env, env...)
		out, err := c.Output()
		if err != nil {
			return string(out), 1
		}
		return string(out), 0
	})
	return login, func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("wp never ran: %v", err)
		}
		return string(b)
	}
}

// stdoutOf returns what run writes to os.Stdout, and its error.
func stdoutOf(t *testing.T, run func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		out <- string(b)
	}()
	stdout := os.Stdout
	os.Stdout = w
	runErr := run()
	os.Stdout = stdout
	w.Close()
	return <-out, runErr
}

// TestScriptsRunInTheSitePath checks that the shortcuts that send a script run
// it in the site's WordPress path, as typed commands do, not in the directory
// the SSH login starts in.
func TestScriptsRunInTheSitePath(t *testing.T) {
	for name, run := range map[string]func(*Globals) error{
		"health":      (&HealthCmd{}).Run,
		"status":      (&StatusCmd{}).Run,
		"clear-cache": (&ClearCacheCmd{}).Run,
		"update-all":  (&UpdateAllCmd{}).Run,
	} {
		t.Run(name, func(t *testing.T) {
			login, calls := shellSite(t)
			if _, err := stdoutOf(t, func() error {
				return run(&Globals{Site: "site", NoCache: true, Yes: true})
			}); err != nil {
				t.Fatal(err)
			}
			if got := calls(); strings.Contains(got, login+": ") {
				t.Errorf("wp ran in the login directory:\n%s", got)
			}
		})
	}
}

// TestUpdateAllReportsFailedSteps checks that update-all still runs every step
// after one fails, and then returns an error that names each failed step.
func TestUpdateAllReportsFailedSteps(t *testing.T) {
	steps := map[string]string{ // step name in the error: text in its command
		"core":    "wp core update",
		"plugins": "wp plugin update",
		"themes":  "wp theme update",
		"cache":   "bash -s",
	}
	for _, failing := range [][]string{{"core", "plugins", "themes", "cache"}, {"core"}, {"themes"}, {"cache"}, nil} {
		t.Run("failing="+strings.Join(failing, "+"), func(t *testing.T) {
			execs := sshSiteReplying(t, "standard", func(command string) (string, uint32) {
				for _, step := range failing {
					if strings.Contains(command, steps[step]) {
						return "", 1
					}
				}
				return "{}", 0
			})
			out, err := stdoutOf(t, func() error {
				return (&UpdateAllCmd{}).Run(&Globals{Site: "site", NoCache: true, Yes: true})
			})
			if got := len(execs()); got != len(steps) {
				t.Errorf("ran %d steps, want all %d", got, len(steps))
			}
			if len(failing) == 0 {
				if err != nil || !strings.Contains(out, "Update complete.") {
					t.Errorf("err = %v, output %q; want a completed update", err, out)
				}
				return
			}
			if err == nil {
				t.Fatalf("no error although %v failed; output:\n%s", failing, out)
			}
			if strings.Contains(out, "Update complete.") {
				t.Errorf("reported a complete update although %v failed", failing)
			}
			for step := range steps {
				if strings.Contains(err.Error(), step) != slices.Contains(failing, step) {
					t.Errorf("err = %q, want it to name exactly %v", err, failing)
				}
			}
		})
	}
}

// TestUpdateAllFailsWhenTheHostIsUnreachable checks the same for a host that
// refuses the connection.
func TestUpdateAllFailsWhenTheHostIsUnreachable(t *testing.T) {
	sshSite(t, "standard")
	port := regexp.MustCompile(`(Port |127\.0\.0\.1:)\d+`)
	for _, name := range []string{".ssh/config", ".config/wpgo/config.json"} {
		file := filepath.Join(os.Getenv("HOME"), name)
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, port.ReplaceAll(b, []byte("${1}1")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stdoutOf(t, func() error {
		return (&UpdateAllCmd{}).Run(&Globals{Site: "site", NoCache: true, Yes: true})
	}); err == nil {
		t.Error("update-all succeeded without reaching the host")
	}
}

// TestRelativePathStaysInTheLoginDirectory checks that scripts and typed
// commands resolve a relative WordPress path from the login directory, also
// when the server's CDPATH has a directory of the same name elsewhere.
func TestRelativePathStaysInTheLoginDirectory(t *testing.T) {
	for name, argv := range map[string][]string{
		"health":      {"health"},
		"status":      {"status"},
		"clear-cache": {"clear-cache"},
		"update-all":  {"--yes", "update-all"},
		"typed":       {"plugin", "activate", "demo"},
		"raw":         {"raw", "plugin", "list"},
		"db export":   {"db", "export", "-"},
	} {
		for _, dir := range []string{"public_html", "sites/demo", "-"} {
			t.Run(name+" in "+dir, func(t *testing.T) {
				elsewhere := t.TempDir()
				login, calls := shellSite(t, "CDPATH="+elsewhere, "OLDPWD="+elsewhere)
				for _, parent := range []string{login, elsewhere} {
					if err := os.MkdirAll(filepath.Join(parent, dir), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if _, _, err := runCLI(t, "-s", "site", "sites", "add", "site", "--wp-path="+dir); err != nil {
					t.Fatal(err)
				}
				_, _, err := runCLI(t, append([]string{"-s", "site", "--no-cache"}, argv...)...)
				for _, line := range strings.Split(strings.TrimSpace(calls()), "\n") {
					if !strings.HasPrefix(line, filepath.Join(login, dir)+": ") {
						t.Errorf("wp ran in another directory: %s", line)
					}
				}
				if err != nil && name != "db export" { // the stand-in wp writes no dump
					t.Error(err)
				}
			})
		}
	}
}
