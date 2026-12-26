package registry

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Metadata holds the wpgo sites.json overlay data.
type Metadata struct {
	Sites map[string]SiteOverlay `json:"sites"`
}

// SiteOverlay contains WordPress-specific metadata that overlays SSH config entries.
type SiteOverlay struct {
	WPPath    string            `json:"wp_path,omitempty"`
	HostType  string            `json:"host_type,omitempty"`
	Groups    []string          `json:"groups,omitempty"`
	Tags      map[string]string `json:"tags,omitempty"`
	RateLimit *RateLimitOverlay `json:"rate_limit,omitempty"`
}

// RateLimitOverlay is the JSON-serializable rate limit config for a site.
type RateLimitOverlay struct {
	DelayMs  int `json:"delay_ms,omitempty"`
	MaxConns int `json:"max_conns,omitempty"`
}

// ToRateLimitConfig converts a RateLimitOverlay to a RateLimitConfig.
func (r *RateLimitOverlay) ToRateLimitConfig() *RateLimitConfig {
	if r == nil {
		return nil
	}
	return &RateLimitConfig{
		Delay:    time.Duration(r.DelayMs) * time.Millisecond,
		MaxConns: r.MaxConns,
	}
}

// LoadMetadata reads sites.json from the given path. Returns an empty Metadata
// if the file does not exist.
func LoadMetadata(path string) (*Metadata, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Metadata{Sites: map[string]SiteOverlay{}}, nil
		}
		return nil, err
	}
	var m Metadata
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if m.Sites == nil {
		m.Sites = map[string]SiteOverlay{}
	}
	return &m, nil
}

// savedOverlay returns what the metadata files in paths hold for alias, as one
// overlay. Each file may add what another leaves out. It fails when two files
// disagree, because either value could send a command to the wrong place.
func savedOverlay(alias string, paths []string, metas []*Metadata) (SiteOverlay, error) {
	var merged SiteOverlay
	source := map[string]string{} // field → the file its value came from
	var conflicts []string
	// take reports whether the current file's value for field is new.
	take := func(path, field, have, value string) bool {
		if value == "" || value == have {
			return false
		}
		if have != "" {
			conflicts = append(conflicts, fmt.Sprintf("%s is %q in %s and %q in %s", field, have, source[field], value, path))
			return false
		}
		source[field] = path
		return true
	}
	number := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}

	for i, meta := range metas {
		path, o := paths[i], meta.Sites[alias]
		if take(path, "wp_path", merged.WPPath, o.WPPath) {
			merged.WPPath = o.WPPath
		}
		if take(path, "host_type", merged.HostType, o.HostType) {
			merged.HostType = o.HostType
		}
		for _, group := range o.Groups {
			if !slices.Contains(merged.Groups, group) {
				merged.Groups = append(merged.Groups, group)
			}
		}
		for _, tag := range slices.Sorted(maps.Keys(o.Tags)) {
			if merged.Tags == nil {
				merged.Tags = map[string]string{}
			}
			if have, ok := merged.Tags[tag]; !ok || take(path, "tag "+tag, have, o.Tags[tag]) {
				merged.Tags[tag] = o.Tags[tag]
				source["tag "+tag] = path
			}
		}
		if o.RateLimit != nil {
			if merged.RateLimit == nil {
				merged.RateLimit = &RateLimitOverlay{}
			}
			if take(path, "delay_ms", number(merged.RateLimit.DelayMs), number(o.RateLimit.DelayMs)) {
				merged.RateLimit.DelayMs = o.RateLimit.DelayMs
			}
			if take(path, "max_conns", number(merged.RateLimit.MaxConns), number(o.RateLimit.MaxConns)) {
				merged.RateLimit.MaxConns = o.RateLimit.MaxConns
			}
		}
	}
	if len(conflicts) > 0 {
		return SiteOverlay{}, fmt.Errorf("site %q has two different settings: %s. Set the path or host type with `wpgo sites add %s`, which saves it in both files, or make the files agree by hand",
			alias, strings.Join(conflicts, "; "), alias)
	}
	return merged, nil
}

// SaveMetadata writes sites.json to the given path using atomic write
// (write to temp file, then rename).
func SaveMetadata(m *Metadata, path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	// Atomic write: temp file + rename.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
