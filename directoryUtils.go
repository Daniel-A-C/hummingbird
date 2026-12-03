package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SortField determines the primary attribute used to sort directory entries.
type SortField int

const (
	sortName SortField = iota
	sortModified
	sortSize
	sortKind
)

func (sf SortField) Label() string {
	switch sf {
	case sortModified:
		return "Mod"
	case sortSize:
		return "Size"
	case sortKind:
		return "Kind"
	default:
		return "Name"
	}
}

func (sf SortField) Next() SortField {
	return (sf + 1) % 4
}

// IconMode controls optional file/folder icons in directory listings.
type IconMode int

const (
	iconsNone IconMode = iota
	iconsASCII
	iconsNerd
)

func (im IconMode) Label() string {
	switch im {
	case iconsASCII:
		return "ASCII"
	case iconsNerd:
		return "NERD"
	default:
		return "OFF"
	}
}

func (im IconMode) Next() IconMode {
	return (im + 1) % 3
}

// Entry represents a single filesystem item displayed in Hummingbird.
type Entry struct {
	Name            string
	Path            string
	Ext             string
	Size            int64
	ModTime         time.Time
	IsDir           bool
	IsExecutable    bool
	IsHidden        bool
	IsCloudOnly     bool
	IsSymlink       bool
	IsBrokenSymlink bool
}

// DisplayName returns the formatted name shown in the directory list.
func (e Entry) DisplayName() string {
	switch {
	case e.IsCloudOnly:
		return e.Name + " ☁"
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

// Icon returns the optional prefix icon for the entry according to mode.
func (e Entry) Icon(mode IconMode) string {
	switch mode {
	case iconsASCII:
		switch {
		case e.IsBrokenSymlink:
			return "!"
		case e.IsDir:
			return "▪"
		case e.IsSymlink:
			return "›"
		case e.IsExecutable:
			return "›"
		default:
			return "·"
		}
	case iconsNerd:
		switch {
		case e.IsBrokenSymlink:
			return "󰌺"
		case e.IsDir && e.IsSymlink:
			return "󰉒"
		case e.IsDir:
			return "󰉋"
		case e.IsSymlink:
			return "󰌷"
		case e.IsExecutable:
			return "󰆍"
		}
		switch e.Ext {
		case "go":
			return ""
		case "md", "markdown":
			return ""
		case "json", "yaml", "yml", "toml":
			return ""
		case "sh", "zsh", "bash":
			return ""
		case "png", "jpg", "jpeg", "gif", "webp", "svg":
			return "󰋩"
		case "zip", "tar", "gz", "bz2", "xz", "7z":
			return "󰗄"
		case "pdf":
			return "󰈦"
		default:
			return "󰈔"
		}
	default:
		return ""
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
		rawName := de.Name()
		name := rawName
		isCloudOnly := false
		if realName, ok := ParseICloudPlaceholder(rawName); ok {
			isCloudOnly = true
			name = realName
		}
		isHidden := strings.HasPrefix(name, ".")
		if !showHidden && isHidden {
			continue
		}

		fullPath := filepath.Join(dir, rawName)
		isSymlink := de.Type()&os.ModeSymlink != 0
		isDir := de.IsDir()
		isExecutable := false
		isBroken := false
		var size int64
		var modTime time.Time

		if isSymlink {
			info, statErr := os.Stat(fullPath)
			if statErr != nil {
				isBroken = true
				if linfo, lerr := de.Info(); lerr == nil {
					modTime = linfo.ModTime()
				}
			} else {
				isDir = info.IsDir()
				modTime = info.ModTime()
				if !isDir {
					size = info.Size()
					isExecutable = info.Mode()&0o111 != 0
				}
			}
		} else {
			if info, infoErr := de.Info(); infoErr == nil {
				modTime = info.ModTime()
				if !isDir {
					size = info.Size()
					isExecutable = info.Mode()&0o111 != 0
				}
			}
		}

		ext := ""
		if !isDir {
			ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		}

		entries = append(entries, Entry{
			Name:            name,
			Path:            fullPath,
			Ext:             ext,
			Size:            size,
			ModTime:         modTime,
			IsDir:           isDir,
			IsExecutable:    isExecutable,
			IsHidden:        isHidden,
			IsCloudOnly:     isCloudOnly,
			IsSymlink:       isSymlink,
			IsBrokenSymlink: isBroken,
		})
	}

	return entries, nil
}

// SortEntries sorts entries in-place by field, direction, and folders-first preference.
func SortEntries(entries []Entry, field SortField, desc bool, foldersFirst bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if foldersFirst && a.IsDir != b.IsDir {
			return a.IsDir
		}

		var cmp int
		switch field {
		case sortModified:
			switch {
			case a.ModTime.Before(b.ModTime):
				cmp = -1
			case a.ModTime.After(b.ModTime):
				cmp = 1
			}
		case sortSize:
			switch {
			case a.Size < b.Size:
				cmp = -1
			case a.Size > b.Size:
				cmp = 1
			}
		case sortKind:
			if a.IsDir != b.IsDir {
				if a.IsDir {
					cmp = -1
				} else {
					cmp = 1
				}
			} else {
				cmp = strings.Compare(a.Ext, b.Ext)
			}
		}

		if cmp == 0 {
			cmp = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			if cmp == 0 {
				cmp = strings.Compare(a.Name, b.Name)
			}
		}

		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

// FormatSize formats a file size into a compact human-readable string.
func FormatSize(bytes int64, isDir bool) string {
	if isDir {
		return "--"
	}
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
		tb = gb * 1024
	)
	switch {
	case bytes >= tb:
		return fmt.Sprintf("%.1f TB", float64(bytes)/float64(tb))
	case bytes >= gb:
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(gb))
	case bytes >= mb:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(mb))
	case bytes >= kb:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(kb))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// FormatRelativeTime formats a modification timestamp relative to now in a compact column.
func FormatRelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return "--"
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return t.Format("Jan 02")
	default:
		return t.Format("2006")
	}
}

// ParentDir returns the parent directory of dir, or dir itself if already at root.
func ParentDir(dir string) string {
	return filepath.Dir(dir)
}
