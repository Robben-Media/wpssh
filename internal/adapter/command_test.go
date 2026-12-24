package adapter

import (
	"testing"

	"github.com/builtbyrobben/wpssh/internal/registry"
	"github.com/builtbyrobben/wpssh/internal/wpcli"
)

// The MCP server and the CLI both build their commands here.
func TestBuildCommandRefusesOnlyOnWPEngine(t *testing.T) {
	cmd := wpcli.New("option", "update").Arg("blogname").Arg("My Site")
	got, err := BuildCommand(&registry.Site{Hostname: "example.com", WPPath: "/w"}, cmd)
	if want := "cd '/w' && wp option update 'blogname' 'My Site'"; err != nil || got != want {
		t.Fatalf("standard host: %q, %v, want %q", got, err, want)
	}
	for _, site := range []*registry.Site{
		{Hostname: "x.ssh.wpengine.net", WPPath: "/w"},
		{Hostname: "example.com", HostType: "wpengine", WPPath: "/w"},
	} {
		if got, err := BuildCommand(site, cmd); err == nil {
			t.Errorf("%s: built %q, want an error", site.Hostname, got)
		}
	}
}
