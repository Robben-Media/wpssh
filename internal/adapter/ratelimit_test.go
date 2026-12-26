package adapter

import (
	"testing"
	"time"

	"github.com/builtbyrobben/wpssh/internal/config"
	"github.com/builtbyrobben/wpssh/internal/registry"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
)

const testHost = "192.0.2.77:22"

func siteOnTestHost(own *registry.RateLimitConfig) *registry.Site {
	return &registry.Site{Alias: "site", Hostname: "192.0.2.77", CanonicalHost: testHost, RateLimit: own}
}

// TestHostConfigsPrecedence checks which setting decides a host's limit.
func TestHostConfigsPrecedence(t *testing.T) {
	cfg := &config.Config{DefaultRateLimit: config.RateLimitEntry{Delay: 2 * time.Second, MaxConns: 2}}
	withHost := &config.Config{
		DefaultRateLimit: cfg.DefaultRateLimit,
		RateLimits:       map[string]config.RateLimitEntry{testHost: {Delay: 4 * time.Second, MaxConns: 4}},
	}
	for _, tc := range []struct {
		name  string
		cfg   *config.Config
		sites []*registry.RateLimitConfig
		want  internalssh.HostConfig
	}{
		{"default", cfg, []*registry.RateLimitConfig{nil}, internalssh.HostConfig{Delay: 2 * time.Second, MaxConns: 2}},
		{"host", withHost, []*registry.RateLimitConfig{nil}, internalssh.HostConfig{Delay: 4 * time.Second, MaxConns: 4}},
		{"site", withHost, []*registry.RateLimitConfig{{Delay: time.Second, MaxConns: 1}}, internalssh.HostConfig{Delay: time.Second, MaxConns: 1}},
		{"site, one field", withHost, []*registry.RateLimitConfig{{MaxConns: 1}}, internalssh.HostConfig{Delay: 4 * time.Second, MaxConns: 1}},
		{"strictest of a shared host", cfg, []*registry.RateLimitConfig{{Delay: 9 * time.Second}, {MaxConns: 1}, nil}, internalssh.HostConfig{Delay: 9 * time.Second, MaxConns: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites := make([]*registry.Site, len(tc.sites))
			for i, own := range tc.sites {
				sites[i] = siteOnTestHost(own)
			}
			if got := HostConfigs(tc.cfg, sites); len(got) != 1 || got[testHost] != tc.want {
				t.Errorf("limits = %v, want %v for %s", got, tc.want, testHost)
			}
		})
	}
}

// TestHostConfigsMatchesAHostWithoutPort checks that an entry without a port,
// as the built-in one is written, applies to its host on any port, and that
// one with the port goes before it.
func TestHostConfigsMatchesAHostWithoutPort(t *testing.T) {
	defaults := config.DefaultConfig()
	site := &registry.Site{Alias: "site", CanonicalHost: "192.0.2.10:2222"}
	if got, want := HostConfigs(&defaults, []*registry.Site{site})[site.CanonicalHost], (internalssh.HostConfig{Delay: 3 * time.Second, MaxConns: 1}); got != want {
		t.Errorf("built-in limit = %v, want %v", got, want)
	}

	defaults.RateLimits[site.CanonicalHost] = config.RateLimitEntry{Delay: time.Second, MaxConns: 2}
	if got, want := HostConfigs(&defaults, []*registry.Site{site})[site.CanonicalHost], (internalssh.HostConfig{Delay: time.Second, MaxConns: 2}); got != want {
		t.Errorf("limit with the port = %v, want %v", got, want)
	}

	six := &registry.Site{Alias: "six", CanonicalHost: "[2001:db8::1]:22"}
	defaults.RateLimits["2001:db8::1"] = config.RateLimitEntry{Delay: 5 * time.Second, MaxConns: 1}
	if got := HostConfigs(&defaults, []*registry.Site{six})[six.CanonicalHost]; got.Delay != 5*time.Second {
		t.Errorf("IPv6 limit = %v, want the entry's 5s", got)
	}
}
