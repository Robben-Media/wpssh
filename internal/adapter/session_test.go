package adapter

import (
	"testing"
	"time"

	"github.com/builtbyrobben/wpssh/internal/registry"
)

// TestSessionLimitFollowsTheGateway checks that WP Engine's session limit holds
// for its hostnames whatever host type is saved, and for no other host.
func TestSessionLimitFollowsTheGateway(t *testing.T) {
	for _, tc := range []struct {
		hostname, hostType string
		limited            bool
	}{
		{"demo.ssh.wpengine.net", "auto", true},
		{"demo.ssh.wpengine.net", "standard", true},
		{"DEMO.SSH.WPENGINE.NET", "standard", true},
		{"192.0.2.10", "wpengine", true},
		{"192.0.2.10", "standard", false},
	} {
		t.Run(tc.hostname+" saved as "+tc.hostType, func(t *testing.T) {
			ctx, cancel := sessionContext(t.Context(), &registry.Site{Hostname: tc.hostname, HostType: tc.hostType})
			defer cancel()
			deadline, limited := ctx.Deadline()
			if limited != tc.limited || limited && time.Until(deadline) > 10*time.Minute {
				t.Errorf("limited = %v until %v, want %v within ten minutes", limited, deadline, tc.limited)
			}
		})
	}
}
