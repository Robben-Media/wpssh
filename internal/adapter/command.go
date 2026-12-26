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
	if BehindGateway(site) {
		if err := cmd.CheckGateway(); err != nil {
			return "", fmt.Errorf("%s: %w", site.Alias, err)
		}
	}
	return cmd.Build(site.WPPath), nil
}

// ScriptCommand returns the remote command line that runs a script from its
// stdin in site's WordPress path, as BuildCommand does for a wp command. The
// script is not part of it, because WP Engine's gateway loses the text of a
// heredoc.
func ScriptCommand(site *registry.Site) string {
	return wpcli.InPath(site.WPPath) + "bash -s"
}
