package registry

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLockMetadataKeepsOthersOut checks that a second lock waits for the first
// when both reach the same file, directly, through a link to it, or through a
// link to its directory, or by a relative path, and that one call may name the
// same file twice.
func TestLockMetadataKeepsOthersOut(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"real", "other"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "real", "sites.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileLink := filepath.Join(root, "other", "sites.json")
	if err := os.Symlink(file, fileLink); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "real"), dirLink); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing", "sites.json")
	t.Chdir(root)
	relative := filepath.Join("real", "sites.json")

	for name, paths := range map[string][]string{
		"the same file":       {file},
		"a link to the file":  {fileLink},
		"a link to its place": {filepath.Join(dirLink, "sites.json")},
		"a relative path":     {relative},
		"all of them":         {missing, filepath.Join(dirLink, "sites.json"), fileLink, relative, file},
	} {
		t.Run(name, func(t *testing.T) {
			var unlock func()
			first := make(chan error, 1)
			go func() {
				var err error
				unlock, err = LockMetadata(paths...)
				first <- err
			}()
			select {
			case err := <-first:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the lock waits for itself")
			}
			second := make(chan error, 1)
			go func() {
				unlock, err := LockMetadata(file)
				if err == nil {
					unlock()
				}
				second <- err
			}()
			select {
			case err := <-second:
				t.Errorf("the second lock did not wait: %v", err)
				unlock()
			case <-time.After(50 * time.Millisecond):
				unlock()
				if err := <-second; err != nil {
					t.Error(err)
				}
			}
		})
	}
}
