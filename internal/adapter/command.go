package adapter

import (
	"fmt"

	"github.com/builtbyrobben/wpssh/internal/registry"
	"github.com/builtbyrobben/wpssh/internal/wpcli"
)

// BuildCommand returns the remote command line that runs cmd on site. It fails
// when wp would read one of cmd's values as an option and, for WP Engine, when
// the gateway would change one.
func BuildCommand(site *registry.Site, cmd *wpcli.Command) (string, error) {
	if err := cmd.CheckOptions(); err != nil {
		return "", fmt.Errorf("%s: %w", site.Alias, err)
	}
	if _, ok := ForSite(site).(*WPEngineAdapter); ok {
		if err := cmd.CheckGateway(); err != nil {
			return "", fmt.Errorf("%s: %w", site.Alias, err)
		}
	}
	return cmd.Build(site.WPPath), nil
}

// BuildScript returns the remote command line that runs script in site's
// WordPress path, as BuildCommand does for a wp command. script must be fixed
// text, because it is sent as it is.
func BuildScript(site *registry.Site, script string) string {
	return "cd " + remotePathExpr(site.WPPath) + " && " + script
}
