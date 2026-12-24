package adapter

import (
	"fmt"

	"github.com/builtbyrobben/wpssh/internal/registry"
	"github.com/builtbyrobben/wpssh/internal/wpcli"
)

// BuildCommand returns the remote command line that runs cmd on site. For WP
// Engine it fails when the gateway would change one of cmd's values.
func BuildCommand(site *registry.Site, cmd *wpcli.Command) (string, error) {
	if _, ok := ForSite(site).(*WPEngineAdapter); ok {
		if err := cmd.CheckGateway(); err != nil {
			return "", fmt.Errorf("%s: %w", site.Alias, err)
		}
	}
	return cmd.Build(site.WPPath), nil
}
