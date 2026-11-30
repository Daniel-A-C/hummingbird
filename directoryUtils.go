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
	IsExecutable    bool
	IsHidden        bool
	IsSymlink       bool
	IsBrokenSymlink bool
}

// DisplayName returns the formatted name shown in the directory list.
func (e Entry) DisplayName() string {
	switch {
	case e.IsDir && e.IsSymlink:
		return e.Name + "/ →"
	case e.IsDir:
		return e.Name + "/"
	case e.IsBrokenSymlink:
		return e.Name + " ✗"
	case e.IsSymlink:
		return e.Name + " →"
	case e.IsExecutable:
		return e.Name + "*"
	default:
		return e.Name
	}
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
		isHidden := strings.HasPrefix(name, ".")
		if !showHidden && isHidden {
			continue
		}

		fullPath := filepath.Join(dir, name)
		isSymlink := de.Type()&os.ModeSymlink != 0
		isDir := de.IsDir()
		isExecutable := false
		isBroken := false

		if isSymlink {
			info, statErr := os.Stat(fullPath)
			if statErr != nil {
				isBroken = true
			} else {
				isDir = info.IsDir()
				if !isDir {
					isExecutable = info.Mode()&0o111 != 0
				}
			}
		} else if !isDir {
			if info, infoErr := de.Info(); infoErr == nil {
				isExecutable = info.Mode()&0o111 != 0
			}
		}

		entries = append(entries, Entry{
			Name:            name,
			Path:            fullPath,
			IsDir:           isDir,
			IsExecutable:    isExecutable,
			IsHidden:        isHidden,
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
