package registry

import (
	"encoding/json"
	"errors"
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
// if the file does not exist. A link that leads nowhere is an error: its target
// may only be away for now, and without the saved path and host type a command
// would go to the wrong place.
func LoadMetadata(path string) (*Metadata, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if err := checkLinks(path); err != nil {
				return nil, err
			}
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

// checkLinks fails when path, or a directory on the way to it, is a link whose
// target cannot be found. Such a path looks missing but may hold a file.
func checkLinks(path string) error {
	for p := path; ; p = filepath.Dir(p) {
		_, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) && p != filepath.Dir(p) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("%s is a link and its target cannot be reached. Bring the target back, or remove the link if it is no longer needed: %w", p, err)
		}
		return nil
	}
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

// MetadataFile is a metadata file's path and the content to save there.
type MetadataFile struct {
	Path     string
	Metadata *Metadata
}

// rename is os.Rename, replaced in tests to fail after every file was staged.
var rename = os.Rename

// SaveMetadata saves all of files or none. It writes every new content and a
// copy of every old one next to its file first, which also proves that each
// directory can be written, and only then renames the new ones into place. If
// a rename fails, it puts the files before it back. The error says what state
// the files are in.
func SaveMetadata(files ...MetadataFile) error {
	staged := make([]stagedFile, 0, len(files))
	defer func() {
		for _, s := range staged {
			_ = os.Remove(s.next)
			if !s.keepBackup {
				_ = os.Remove(s.backup)
			}
		}
	}()
	for _, f := range files {
		s := stagedFile{path: f.Path}
		err := s.stage(f.Metadata)
		staged = append(staged, s)
		if err != nil {
			return fmt.Errorf("nothing was changed, because %s cannot be saved: %w", f.Path, err)
		}
	}

	for i := range staged {
		err := rename(staged[i].next, staged[i].path)
		if err == nil {
			continue
		}
		err = fmt.Errorf("%s cannot be saved: %w", staged[i].path, err)
		var left []error
		for j := range staged[:i] {
			if restoreErr := staged[j].restore(); restoreErr != nil {
				left = append(left, restoreErr)
			}
		}
		if len(left) > 0 {
			return errors.Join(append([]error{err}, left...)...)
		}
		return fmt.Errorf("nothing was changed, because %w", err)
	}
	return nil
}

// stagedFile is a file about to be replaced. next holds the new content.
// backup holds the old one, and is empty when there is no file yet.
type stagedFile struct {
	path, next, backup string
	keepBackup         bool
}

func (s *stagedFile) stage(m *Metadata) error {
	// Replace the file a link points to, not the link.
	if target, err := filepath.EvalSymlinks(s.path); err == nil {
		s.path = target
	} else if err := checkLinks(s.path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if s.next, err = writeBeside(s.path, ".new", append(data, '\n'), 0o600); err != nil {
		return err
	}

	info, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	old, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	s.backup, err = writeBeside(s.path, ".old", old, info.Mode().Perm())
	return err
}

// restore puts the old state back after next was renamed into place.
func (s *stagedFile) restore() error {
	if s.backup == "" {
		if err := os.Remove(s.path); err != nil {
			return fmt.Errorf("%s is new and could not be removed again: %w", s.path, err)
		}
		return nil
	}
	if err := rename(s.backup, s.path); err != nil {
		s.keepBackup = true
		return fmt.Errorf("%s was changed and could not be put back, its old content is in %s: %w", s.path, s.backup, err)
	}
	return nil
}

// writeBeside writes data to a new file next to path and returns its name,
// also when writing failed after the file was created.
func writeBeside(path, suffix string, data []byte, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*"+suffix)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	return f.Name(), errors.Join(err, f.Chmod(mode), f.Close())
}
