package cmd

import (
	"encoding/json"
	"fmt"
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
// per run. env adds variables to the server's shell; wp fails for the
// arguments in FAILING, and first runs the bash code in STUB.
func shellSite(t *testing.T, env ...string) (login string, calls func() string) {
	t.Helper()
	return shellSiteBehind(t, "standard", func(e remoteExec) remoteExec { return e }, env...)
}

// shellSiteBehind is shellSite for a host of hostType that runs what gateway
// makes of each request.
func shellSiteBehind(t *testing.T, hostType string, gateway func(remoteExec) remoteExec, env ...string) (login string, calls func() string) {
	t.Helper()
	login = t.TempDir()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	wp := "#!/bin/bash\necho \"$PWD: $*\" >> " + log + "\neval \"$STUB\"\nif [ \"$*\" = \"$FAILING\" ]; then exit 1; fi\ncase \"$*\" in\n*count*) echo 0;;\n*json*) echo '[]';;\n*) echo ok;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "wp"), []byte(wp), 0o700); err != nil {
		t.Fatal(err)
	}
	sshSiteRunning(t, hostType, func(e remoteExec) remoteAnswer {
		e = gateway(e)
		c := exec.Command("bash", "-c", e.command)
		c.Stdin = strings.NewReader(e.stdin)
		c.Dir = login
		c.Env = []string{"PATH=" + bin + ":" + login + "/bin:/usr/bin:/bin", "HOME=" + login}
		c.Env = append(c.Env, env...)
		var stderr strings.Builder
		c.Stderr = &stderr
		out, err := c.Output()
		answer := remoteAnswer{stdout: string(out), stderr: stderr.String()}
		if err != nil {
			answer.status = 1
		}
		return answer
	})
	return login, func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("wp never ran: %v", err)
		}
		return string(b)
	}
}

// cacheReport is what cache-clear.sh prints when all went well.
const cacheReport = `{"status":"ok","steps":[{"step":"cache_flush","status":"ok"}]}`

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
				return cacheReport, 0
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
			if only := len(failing) == 1 && failing[0] == "cache"; strings.Contains(err.Error(), "all updates ran") != only {
				t.Errorf("err = %q; want it to say that the updates ran only when just the cache step failed", err)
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

// TestUpdateAllDropsStoredResults checks that the lists read before update-all
// are asked for again after it, also when a step failed.
func TestUpdateAllDropsStoredResults(t *testing.T) {
	reads := [][]string{{"plugin", "list"}, {"theme", "list"}, {"core", "version"}, {"core", "check-update"}}
	for _, themes := range []uint32{0, 1} {
		t.Run(fmt.Sprintf("themes exit %d", themes), func(t *testing.T) {
			execs := sshSiteReplying(t, "standard", func(command string) (string, uint32) {
				if strings.Contains(command, "theme update") {
					return "", themes
				}
				if strings.Contains(command, "bash -s") {
					return cacheReport, 0
				}
				return "[]", 0
			})
			readAll := func() int {
				t.Helper()
				before := len(execs())
				for _, argv := range reads {
					if _, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...); err != nil {
						t.Fatal(err)
					}
				}
				return len(execs()) - before
			}
			readAll()
			if got := readAll(); got != 0 {
				t.Fatalf("a second read asked the site %d times, want 0", got)
			}
			if _, _, err := runCLI(t, "-s", "site", "--yes", "update-all"); (err != nil) != (themes != 0) {
				t.Fatal(err)
			}
			if got := readAll(); got != len(reads) {
				t.Errorf("after update-all %d of %d reads asked the site", got, len(reads))
			}
		})
	}
}

// TestUpdateAllPrintsOnlyJSONInJSONMode checks that stdout is one JSON value
// with the outcome of every step, and progress goes to stderr.
func TestUpdateAllPrintsOnlyJSONInJSONMode(t *testing.T) {
	for _, themes := range []uint32{0, 1} {
		t.Run(fmt.Sprintf("themes exit %d", themes), func(t *testing.T) {
			sshSiteAnswering(t, "standard", func(command string) remoteAnswer {
				if strings.Contains(command, "theme update") && themes != 0 {
					return remoteAnswer{stderr: "Error: demo\n", status: themes}
				}
				return remoteAnswer{stdout: cacheReport}
			})
			out, progress, err := runCLI(t, "-s", "site", "--json", "--yes", "update-all")
			if (err != nil) != (themes != 0) {
				t.Errorf("err = %v with themes exit %d", err, themes)
			}
			var got struct {
				Status string
				Steps  []struct{ Step, Status, Error string }
			}
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("stdout is not one JSON value: %v\n%s", err, out)
			}
			want := `{ok [{core ok } {plugins ok } {themes ok } {cache ok }]}`
			if themes != 0 {
				want = `{failed [{core ok } {plugins ok } {themes failed exit 1: Error: demo} {cache ok }]}`
			}
			if s := fmt.Sprint(got); s != want {
				t.Errorf("result = %s, want %s", s, want)
			}
			if !strings.Contains(progress, "Updating core") {
				t.Errorf("stderr = %q, want the progress", progress)
			}
		})
	}

	t.Run("not confirmed", func(t *testing.T) {
		fakeSite(t, "standard")
		if out, _, err := runCLI(t, "-s", "site", "--json", "update-all"); err == nil || out != "" {
			t.Errorf("stdout = %q, %v; want only an error", out, err)
		}
	})
}

// TestUpdateAllPreviewClaimsNothing checks that a dry run shows the commands
// and does not report steps as done.
func TestUpdateAllPreviewClaimsNothing(t *testing.T) {
	for _, format := range []string{"--json", "--plain"} {
		t.Run(format, func(t *testing.T) {
			fakeSite(t, "standard")
			out, preview, err := runCLI(t, "-s", "site", format, "--yes", "--dry-run", "update-all")
			if err != nil || out != "" || strings.Count(preview, "[dry-run]") != 4 {
				t.Errorf("stdout = %q, stderr = %q, %v; want only the four commands", out, preview, err)
			}
		})
	}
}

// TestFailedCacheStepIsAnError runs the real cache script with a wp that fails
// one of its steps, and checks that clear-cache still prints every step and
// that it and update-all exit non-zero and name the step.
func TestFailedCacheStepIsAnError(t *testing.T) {
	for name, argv := range map[string][]string{
		"table":      {"clear-cache"},
		"as JSON":    {"--json", "clear-cache"},
		"update-all": {"--yes", "update-all"},
	} {
		for failing, step := range map[string]string{
			"cache flush":            "cache_flush",
			"transient delete --all": "transient_delete",
			"rewrite flush":          "rewrite_flush",
			"litespeed-purge all":    "litespeed_purge",
			"rocket clean --confirm": "wp_rocket_clean",
			"nothing":                "",
		} {
			t.Run(name+" failing "+failing, func(t *testing.T) {
				_, calls := shellSite(t, "FAILING="+failing)
				out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...)
				if !strings.Contains(calls(), "rocket clean") {
					t.Errorf("not every step ran:\n%s", calls())
				}
				if step == "" {
					if err != nil {
						t.Errorf("without a failure: %v\n%s", err, out)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error()+out, step) {
					t.Errorf("err = %v, want one that names %s\n%s", err, step, out)
				}
				switch name {
				case "table":
					if strings.Count(out, "OK") != 4 || strings.Count(out, "FAILED") != 1 {
						t.Errorf("printed %q, want all five steps and one of them failed", out)
					}
				case "as JSON":
					var report struct{ Status string }
					if err := json.Unmarshal([]byte(out), &report); err != nil || report.Status != "failed" {
						t.Errorf("printed %q, %v; want status failed", out, err)
					}
				case "update-all":
					if strings.Contains(out, "Update complete.") {
						t.Errorf("printed %q although the cache was not cleared", out)
					}
				}
			})
		}
	}
}

// TestFailedPluginCheckIsAFailedCacheStep checks that a cache plugin is skipped
// only when the site says that it is not active, not when it gave no answer.
func TestFailedPluginCheckIsAFailedCacheStep(t *testing.T) {
	for plugin, step := range map[string]string{"litespeed-cache": "litespeed_purge", "wp-rocket": "wp_rocket_clean"} {
		for _, argv := range [][]string{{"clear-cache"}, {"--yes", "update-all"}} {
			for name, tc := range map[string]struct {
				answer string
				fails  bool
			}{
				"not active":    {"exit 1", false},
				"PHP warning":   {"echo 'PHP Warning:  Something' >&2; exit 1", false},
				"crash":         {"exit 255", true},
				"wp missing":    {"exit 127", true},
				"database down": {"echo 'Error: Error establishing a database connection.' >&2; exit 1", true},
				"in color":      {`printf '\033[31;1mError:\033[0m Error establishing a database connection.\n' >&2; exit 1`, true},
				"second line":   {`printf 'PHP Notice:  Something\n\033[31;1mError:\033[0m Error establishing a database connection.\n' >&2; exit 1`, true},
			} {
				t.Run(plugin+" "+name+" in "+argv[len(argv)-1], func(t *testing.T) {
					shellSite(t, `STUB=case "$*" in "plugin is-active `+plugin+`") `+tc.answer+`;; esac`)
					out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...)
					if (err != nil) != tc.fails {
						t.Errorf("printed %q, %v; want failure = %v", out, err, tc.fails)
					}
					if tc.fails && !strings.Contains(out+fmt.Sprint(err), step) {
						t.Errorf("printed %q, %v; want it to name %s", out, err, step)
					}
				})
			}
		}
	}
}

// TestUpdateAllNamesSkippedCacheSteps checks that update-all says which cache
// steps the site did not need, next to its progress.
func TestUpdateAllNamesSkippedCacheSteps(t *testing.T) {
	for _, format := range []string{"--plain", "--json"} {
		for active, want := range map[string]string{
			"litespeed-cache": "  SKIPPED: wp_rocket_clean\n",
			"wp-rocket":       "  SKIPPED: litespeed_purge\n",
			"*":               "",
		} {
			t.Run(format+" with "+active, func(t *testing.T) {
				shellSite(t, `STUB=case "$*" in "plugin is-active "`+active+`) ;; "plugin is-active "*) exit 1;; esac`)
				progress, stderr, err := runCLI(t, "-s", "site", format, "--yes", "update-all")
				if format == "--json" {
					progress = stderr
				}
				if err != nil || strings.Count(progress, "SKIPPED") != strings.Count(want, "SKIPPED") || !strings.Contains(progress, want) {
					t.Errorf("progress %q, %v; want it to name %q", progress, err, want)
				}
			})
		}
	}
}

// TestCacheReportWithoutSuccessIsAnError checks that both cache commands succeed
// only on a report that says so for each step and as a whole.
func TestCacheReportWithoutSuccessIsAnError(t *testing.T) {
	const step = `{"step":"cache_flush","status":"ok"}`
	for report, ok := range map[string]bool{
		`{"status":"ok","steps":[` + step + `]}`:                                      true,
		`{"status":"failed"}`:                                                         false,
		`{"status":"failed","steps":[` + step + `]}`:                                  false,
		`{"status":"ok","steps":[` + step + `,{"step":"rewrite_flush","status":""}]}`: false,
		`{"status":"ok","steps":[]}`:                                                  false,
		`{"steps":[` + step + `]}`:                                                    false,
		`{}`:                                                                          false,
	} {
		for _, argv := range [][]string{{"clear-cache"}, {"--yes", "update-all"}} {
			t.Run(argv[len(argv)-1]+" "+report, func(t *testing.T) {
				sshSiteReplying(t, "standard", func(command string) (string, uint32) {
					if strings.Contains(command, "bash -s") {
						return report, 0
					}
					return "", 0
				})
				if out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...); (err == nil) != ok {
					t.Errorf("printed %q, %v; want success = %v", out, err, ok)
				}
			})
		}
	}
}

// scriptCommands are the shortcuts that run a script on the site, in both forms.
var scriptCommands = [][]string{
	{"health"},
	{"--json", "health"},
	{"status"},
	{"--json", "status"},
	{"clear-cache"},
	{"--json", "clear-cache"},
	{"--yes", "update-all"},
	{"--json", "--yes", "update-all"},
}

// TestScriptsPassTheGatewayWhole runs the real scripts behind a gateway that
// does not pass on a command of several lines. WP Engine's gives bash an empty
// heredoc: either the lines after the first are lost, or all are joined.
func TestScriptsPassTheGatewayWhole(t *testing.T) {
	for name, gateway := range map[string]func(command string) string{
		"later lines lost": func(command string) string { first, _, _ := strings.Cut(command, "\n"); return first },
		"lines joined":     func(command string) string { return strings.ReplaceAll(command, "\n", " ") },
	} {
		for _, argv := range scriptCommands {
			t.Run(name+" "+strings.Join(argv, " "), func(t *testing.T) {
				_, calls := shellSiteBehind(t, "wpengine", func(e remoteExec) remoteExec {
					e.command = gateway(e.command)
					return e
				})
				out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...)
				if err != nil || strings.TrimSpace(out) == "" {
					t.Fatalf("printed %q, %v; want the script's result", out, err)
				}
				last := "rocket clean --confirm" // of cache-clear.sh
				if name := argv[len(argv)-1]; name == "health" || name == "status" {
					last = "eval echo phpversion();"
				}
				if !strings.Contains(calls(), last) {
					t.Errorf("the script did not run to its end:\n%s", calls())
				}
			})
		}
	}
}

// TestCutScriptRunsNothing checks that a script that arrives in part runs none
// of its commands and is an error.
func TestCutScriptRunsNothing(t *testing.T) {
	for _, argv := range [][]string{{"health"}, {"status"}, {"clear-cache"}} {
		t.Run(argv[0], func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			shellSiteBehind(t, "standard", func(e remoteExec) remoteExec {
				e.stdin = e.stdin[:strings.LastIndex(e.stdin, "cat <<ENDJSON")]
				return e
			}, "STUB=touch "+ran)
			if out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...); err == nil {
				t.Errorf("printed %q without an error", out)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Error("a wp command of the cut script ran")
			}
		})
	}
}

// TestUnreadableScriptAnswerIsAnError checks that no script shortcut succeeds
// when the site answers with nothing or with something else than a report, and
// that the error comes with what the site said on stderr.
func TestUnreadableScriptAnswerIsAnError(t *testing.T) {
	for name, answer := range map[string]string{
		"nothing":       "",
		"a blank line":  "\n",
		"other text":    "Welcome to the server\n",
		"empty report":  "{}",
		"half a report": `{"core_version":"7.1.5","plugin_count":`,
		"wrong value":   `{"core_version":"7.1.5","plugin_count":"many"}`,
	} {
		for _, argv := range scriptCommands {
			t.Run(strings.Join(argv, " ")+" "+name, func(t *testing.T) {
				sshSiteAnswering(t, "wpengine", func(command string) remoteAnswer {
					if strings.Contains(command, "bash -s") {
						return remoteAnswer{stdout: answer, stderr: "bash: demo warning\n"}
					}
					return remoteAnswer{}
				})
				out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...)
				if err == nil {
					t.Fatalf("printed %q without an error", out)
				}
				if !strings.Contains(err.Error()+out, "demo warning") {
					t.Errorf("err = %v, output %q; want what the site said", err, out)
				}
			})
		}
	}
}

// TestLostConnectionShowsWhatTheSiteSaid checks the error of a script whose
// connection closes without an exit status.
func TestLostConnectionShowsWhatTheSiteSaid(t *testing.T) {
	for _, argv := range scriptCommands {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			sshSiteAnswering(t, "wpengine", func(command string) remoteAnswer {
				return remoteAnswer{stderr: "demo: session closed\n", lost: strings.Contains(command, "bash -s")}
			})
			out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...)
			if err == nil || !strings.Contains(err.Error()+out, "demo: session closed") {
				t.Errorf("err = %v, output %q; want what the site said", err, out)
			}
		})
	}
}

// TestSiteThatReadsNoScriptShowsWhatItSaid checks the error of a script that
// the site answers with exit 0 before it reads any of it. The client then sees
// either a closed connection or an empty answer.
func TestSiteThatReadsNoScriptShowsWhatItSaid(t *testing.T) {
	for _, argv := range scriptCommands {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			sshSiteServing(t, "wpengine", func(string, io.Reader) remoteAnswer {
				return remoteAnswer{stderr: "demo: no shell here\n"}
			})
			out, _, err := runCLI(t, append([]string{"-s", "site"}, argv...)...)
			if err == nil || !strings.Contains(err.Error()+out, "demo: no shell here") {
				t.Errorf("err = %v, output %q; want what the site said", err, out)
			}
		})
	}
}

// TestScriptPreviewsShowOnlyTheCommand checks that a dry run of the script
// shortcuts prints no result, because there is none.
func TestScriptPreviewsShowOnlyTheCommand(t *testing.T) {
	for _, command := range []string{"health", "status", "clear-cache"} {
		for _, format := range []string{"--json", "--plain"} {
			t.Run(command+" "+format, func(t *testing.T) {
				fakeSite(t, "standard")
				out, preview, err := runCLI(t, "-s", "site", format, "--dry-run", command)
				if err != nil || out != "" || !strings.Contains(preview, "[dry-run]") {
					t.Errorf("stdout = %q, stderr = %q, %v; want only the command", out, preview, err)
				}
			})
		}
	}
}

// TestHealthSaysUnknownForAFailedCount runs the real health script and checks
// that a count or list the site could not give is null in JSON and "unknown"
// in the text forms, while a real zero stays zero.
func TestHealthSaysUnknownForAFailedCount(t *testing.T) {
	keys := []string{"plugin_count", "plugin_updates_available", "theme_count", "db_table_count", "admin_count", "core_updates", "admin_users"}
	report := func(t *testing.T) map[string]any {
		t.Helper()
		out, _, err := runCLI(t, "-s", "site", "--json", "health")
		var got map[string]any
		if err != nil || json.Unmarshal([]byte(out), &got) != nil {
			t.Fatalf("health = %q, %v; want JSON", out, err)
		}
		return got
	}

	for name, stub := range map[string]string{
		"failed":       "exit 1",
		"not a number": "echo 'Warning: demo'; exit 0",
	} {
		t.Run(name, func(t *testing.T) {
			shellSite(t, "STUB="+stub)
			got := report(t)
			for _, key := range keys {
				if value, ok := got[key]; !ok || value != nil {
					t.Errorf("%s = %v, want null", key, value)
				}
			}
			for _, command := range []string{"health", "status"} {
				if out, _, err := runCLI(t, "-s", "site", command); err != nil || !strings.Contains(out, "unknown installed, unknown updates") && !strings.Contains(out, "unknown plugins (unknown updates) | unknown themes") {
					t.Errorf("%s = %q, %v; want unknown counts", command, out, err)
				}
			}
		})
	}

	t.Run("none", func(t *testing.T) {
		shellSite(t, `STUB=case "$*" in *check-update*) exit 0;; esac`)
		got := report(t)
		for _, key := range keys {
			if s := fmt.Sprint(got[key]); s != "0" && s != "[]" {
				t.Errorf("%s = %s, want none", key, s)
			}
		}
		if out, _, err := runCLI(t, "-s", "site", "status"); err != nil || !strings.Contains(out, "0 plugins | 0 themes") {
			t.Errorf("status = %q, %v", out, err)
		}
	})
}

// TestHealthSaysUnknownForAFailedSize checks the two values that the health
// script measures through a pipe.
func TestHealthSaysUnknownForAFailedSize(t *testing.T) {
	for name, printed := range map[string]string{"nothing printed": "", "part of a value printed": "echo 12; "} {
		t.Run(name, func(t *testing.T) {
			login, _ := shellSite(t, `STUB=case "$*" in "db size"*) `+printed+`exit 1;; esac`)
			// A du that fails, found first through the login's PATH.
			bin := filepath.Join(login, "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "du"), []byte("#!/bin/bash\n"+printed+"exit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			out, _, err := runCLI(t, "-s", "site", "--json", "health")
			var got map[string]any
			if err != nil || json.Unmarshal([]byte(out), &got) != nil {
				t.Fatalf("health = %q, %v; want JSON", out, err)
			}
			for _, key := range []string{"db_size", "disk_usage"} {
				if got[key] != "unknown" {
					t.Errorf("%s = %q, want unknown", key, got[key])
				}
			}
		})
	}
}

// TestHealthEscapesItsValues checks that a value with line breaks, quotes, tabs
// and backslashes arrives as it was printed.
func TestHealthEscapesItsValues(t *testing.T) {
	const value = "Deprecated: \"old\\path\"\n\ttab\n8.3.1"
	shellSite(t, `STUB=case "$*" in eval*) printf 'Deprecated: "old\\path"\n\ttab\n8.3.1\n'; exit 0;; esac`)
	out, _, err := runCLI(t, "-s", "site", "--json", "health")
	var got map[string]any
	if err != nil || json.Unmarshal([]byte(out), &got) != nil {
		t.Fatalf("health = %q, %v; want JSON", out, err)
	}
	if got["php_version"] != value {
		t.Errorf("php_version = %q, want %q", got["php_version"], value)
	}
}
