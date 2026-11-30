package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Entry represents a single filesystem item displayed in Hummingbird.
type Entry struct {
	Name            string
	Path            string
	IsDir           bool
	IsSymlink       bool
	IsBrokenSymlink bool
}

// DisplayName returns the formatted name shown in the directory list.
func (e Entry) DisplayName() string {
	if e.IsDir {
		return e.Name + "/"
	}
	return e.Name
}

// ReadDirEntries reads the contents of dir, optionally filtering dotfiles,
// and resolves symlinks so symlinks pointing to directories are navigable.
func ReadDirEntries(dir string, showHidden bool) ([]Entry, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	entries := make([]Entry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}

		fullPath := filepath.Join(dir, name)
		isSymlink := de.Type()&os.ModeSymlink != 0
		isDir := de.IsDir()
		isBroken := false

		if isSymlink {
			info, statErr := os.Stat(fullPath)
			if statErr != nil {
				isBroken = true
			} else {
				isDir = info.IsDir()
			}
		}

		entries = append(entries, Entry{
			Name:            name,
			Path:            fullPath,
			IsDir:           isDir,
			IsSymlink:       isSymlink,
			IsBrokenSymlink: isBroken,
		})
	}

	return entries, nil
}

// ParentDir returns the parent directory of dir, or dir itself if already at root.
func ParentDir(dir string) string {
	return filepath.Dir(dir)
}
