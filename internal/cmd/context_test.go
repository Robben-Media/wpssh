package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegistryDNS(t *testing.T) {
	wpPath := fakeSite(t, "standard")
	home := os.Getenv("HOME")
	if err := os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host other\n HostName other.invalid.\nHost site\n HostName 127.0.0.1\n Port 2222\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "wpgo", "config.json"), []byte(`{"default_site":"site"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var queried atomic.Bool
	old := net.DefaultResolver
	t.Cleanup(func() { net.DefaultResolver = old })
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		queried.Store(true)
		return nil, errors.New("offline")
	}}

	for _, alias := range []string{"", "missing", "other"} {
		t.Run("site="+alias, func(t *testing.T) {
			queried.Store(false)
			rc, err := NewRunContext(&Globals{Site: alias, NoCache: true})
			if err != nil {
				t.Fatal(err)
			}
			defer rc.Close()
			site, err := rc.ResolveSite()
			if queried.Load() != (alias == "other") {
				t.Errorf("unexpected DNS activity: %t", queried.Load())
			}
			if alias == "missing" {
				if err == nil {
					t.Error("unknown alias selected the default")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if alias == "" && (site.WPPath != wpPath || site.CanonicalHost != "127.0.0.1:2222") {
				t.Error("default site lost metadata or canonical host")
			}
			if alias == "other" && site.CanonicalHost != "other.invalid.:22" {
				t.Error("selected site lost the DNS failure fallback")
			}
		})
	}

	for _, tc := range []struct {
		name    string
		run     func(*Globals) error
		flags   Globals
		wantDNS bool
	}{
		{"show", (&SitesShowCmd{Alias: "site"}).Run, Globals{}, false},
		{"test", (&SitesTestCmd{All: true}).Run, Globals{DryRun: true}, false},
		{"table", (&SitesListCmd{}).Run, Globals{}, false},
		{"json", (&SitesListCmd{}).Run, Globals{JSON: true}, true},
		{"group", (&SitesListCmd{}).Run, Globals{Group: "prime-vps"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queried.Store(false)
			if err := tc.run(&tc.flags); err != nil {
				t.Fatal(err)
			}
			if queried.Load() != tc.wantDNS {
				t.Errorf("unexpected DNS activity: %t", queried.Load())
			}
		})
	}
}

// TestSavedDelayReachesTheConnection checks that the delay saved by setup, or
// for the site itself, spaces the commands. The built-in delay is shorter.
func TestSavedDelayReachesTheConnection(t *testing.T) {
	const delay = 700 * time.Millisecond
	for name, save := range map[string]func(t *testing.T){
		"default": func(t *testing.T) {
			t.Helper()
			setConfig(t, "default_rate_limit", map[string]any{"delay": delay})
		},
		"site": func(t *testing.T) {
			t.Helper()
			overlay := fmt.Sprintf(`{"sites":{"site":{"rate_limit":{"delay_ms":%d}}}}`, delay.Milliseconds())
			if err := os.WriteFile(filepath.Join(filepath.Dir(configPath()), "sites.json"), []byte(overlay), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			sshSite(t, "standard")
			setConfig(t, "rate_limits", map[string]any{})
			save(t)
			start := time.Now()
			if _, _, err := runCLI(t, "-s", "site", "plugin", "activate", "demo"); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(start); took < delay {
				t.Errorf("the command started after %s, want at least the saved %s", took, delay)
			}
		})
	}
}

// TestHostLimitWithoutAConnectionCountStillRuns checks that a saved host entry
// which sets only a delay, or a count below one, does not stop every command.
func TestHostLimitWithoutAConnectionCountStillRuns(t *testing.T) {
	for name, count := range map[string]any{"missing": nil, "zero": 0, "negative": -1} {
		t.Run(name, func(t *testing.T) {
			sshSite(t, "standard")
			entry := map[string]any{"delay": time.Millisecond}
			if count != nil {
				entry["max_conns"] = count
			}
			setConfig(t, "rate_limits", map[string]any{"127.0.0.1": entry})
			done := make(chan error, 1)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						done <- fmt.Errorf("panic: %v", r)
					}
				}()
				done <- (&PluginActivateCmd{Plugin: "demo"}).Run(&Globals{Site: "site", NoCache: true})
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(3 * time.Second):
				t.Error("the command never started")
			}
		})
	}
}
