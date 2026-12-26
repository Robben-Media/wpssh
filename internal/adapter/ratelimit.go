package adapter

import (
	"net"

	"github.com/builtbyrobben/wpssh/internal/config"
	"github.com/builtbyrobben/wpssh/internal/registry"
	internalssh "github.com/builtbyrobben/wpssh/internal/ssh"
)

// HostConfigs returns the rate limit for the host of every site, keyed as the
// limiter looks it up. A host has its own entry in the config or the config's
// default, and a site's own setting takes precedence over both. Sites that
// share a host share its limit, so the strictest of their settings holds.
func HostConfigs(cfg *config.Config, sites []*registry.Site) map[string]internalssh.HostConfig {
	hosts := make(map[string]internalssh.HostConfig, len(sites))
	for _, site := range sites {
		limit := hostLimit(cfg, site)
		if own := site.RateLimit; own != nil {
			if own.Delay > 0 {
				limit.Delay = own.Delay
			}
			if own.MaxConns > 0 {
				limit.MaxConns = own.MaxConns
			}
		}
		if other, ok := hosts[site.CanonicalHost]; ok {
			limit.Delay = max(limit.Delay, other.Delay)
			limit.MaxConns = min(limit.MaxConns, other.MaxConns)
		}
		hosts[site.CanonicalHost] = limit
	}
	return hosts
}

// hostLimit returns the config's limit for the site's host. An entry may name
// the host with its port, or without one for every port.
func hostLimit(cfg *config.Config, site *registry.Site) internalssh.HostConfig {
	entry, ok := cfg.RateLimits[site.CanonicalHost]
	if address, _, err := net.SplitHostPort(site.CanonicalHost); !ok && err == nil {
		entry, ok = cfg.RateLimits[address]
	}
	if !ok {
		entry = cfg.DefaultRateLimit
	}
	limit := internalssh.HostConfig{Delay: entry.Delay, MaxConns: entry.MaxConns}
	if limit.MaxConns <= 0 {
		// Without a count no command could ever start, so it is unset.
		limit.MaxConns = cfg.DefaultRateLimit.MaxConns
	}
	if limit.MaxConns <= 0 {
		limit.MaxConns = internalssh.DefaultHostConfig.MaxConns
	}
	return limit
}
