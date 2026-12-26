package cmd

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// shellSite is an sshSite whose server runs each command in bash, starting in
// the login directory, with a stand-in `wp` that succeeds and logs the
// directory it ran in. calls returns that log, one "directory: arguments" line
// per run.
func shellSite(t *testing.T) (login string, calls func() string) {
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
