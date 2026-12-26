package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// LockMetadata waits until no other run is changing the metadata files in
// paths, and keeps other runs out until unlock is called. Hold it from
// LoadMetadata to SaveMetadata, so that a save cannot undo another run's.
//
// It locks the directories that hold the files, because a save replaces the
// file itself. The system drops the lock when the process ends.
func LockMetadata(paths ...string) (unlock func(), err error) {
	var dirs []string
	for _, path := range paths {
		dir, err := metadataDir(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // no file to change, or a broken link, which LoadMetadata reports
		}
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	// Every run takes the locks in the same order, and each only once, because a
	// second lock on a directory would wait for the first.
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)

	var locked []*os.File
	unlock = func() {
		for _, f := range locked {
			_ = f.Close()
		}
	}
	for _, dir := range dirs {
		f, err := os.Open(dir)
		if err == nil {
			locked = append(locked, f)
			err = flock(f)
		}
		if err != nil {
			unlock()
			return nil, fmt.Errorf("nothing was changed, because %s cannot be locked: %w", dir, err)
		}
	}
	return unlock, nil
}

// metadataDir returns the directory that SaveMetadata writes to for path, with
// every link resolved. It is absolute, so that one directory has one name.
func metadataDir(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return filepath.EvalSymlinks(filepath.Dir(path))
	}
	return filepath.Dir(target), err
}

// flock waits for an exclusive lock on f.
func flock(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
