package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ParseICloudPlaceholder detects macOS iCloud evicted placeholder files
// (".<filename>.icloud") and returns the underlying display filename.
func ParseICloudPlaceholder(name string) (string, bool) {
	if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".icloud") {
		return "", false
	}
	inner := name[1 : len(name)-len(".icloud")]
	if inner == "" {
		return "", false
	}
	return inner, true
}

// DiscoverLocalCloudPlaces locates local macOS cloud storage sync directories
// (iCloud Drive, ~/Library/CloudStorage/*, ~/Dropbox, ~/OneDrive).
func DiscoverLocalCloudPlaces(homeDir string) []Place {
	if homeDir == "" {
		return nil
	}
	var places []Place
	seen := make(map[string]bool)

	addDir := func(label, p string) {
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			places = append(places, Place{
				Label:   label,
				Path:    clean,
				Section: "Cloud",
			})
		}
	}

	// 1. iCloud Drive
	icloud := filepath.Join(homeDir, "Library", "Mobile Documents", "com~apple~CloudDocs")
	addDir("iCloud Drive", icloud)

	// 2. macOS File Provider roots (Google Drive, OneDrive, Dropbox, Box, etc.)
	cloudStorage := filepath.Join(homeDir, "Library", "CloudStorage")
	if entries, err := os.ReadDir(cloudStorage); err == nil {
		for _, de := range entries {
			if strings.HasPrefix(de.Name(), ".") {
				continue
			}
			full := filepath.Join(cloudStorage, de.Name())
			addDir(friendlyCloudLabel(de.Name()), full)
		}
	}

	// 3. Classic home-folder cloud roots
	addDir("Dropbox", filepath.Join(homeDir, "Dropbox"))
	addDir("OneDrive", filepath.Join(homeDir, "OneDrive"))

	return places
}

func friendlyCloudLabel(dirName string) string {
	switch {
	case strings.HasPrefix(dirName, "GoogleDrive-"):
		acct := strings.TrimPrefix(dirName, "GoogleDrive-")
		if idx := strings.Index(acct, "@"); idx > 0 {
			acct = acct[:idx]
		}
		if acct != "" {
			return "GDrive (" + acct + ")"
		}
		return "Google Drive"
	case strings.HasPrefix(dirName, "OneDrive-"):
		suffix := strings.TrimPrefix(dirName, "OneDrive-")
		if suffix == "" || strings.EqualFold(suffix, "Personal") {
			return "OneDrive"
		}
		return "OneDrive (" + suffix + ")"
	case strings.HasPrefix(dirName, "Box-"):
		return "Box"
	default:
		return dirName
	}
}

// DownloadCloudFile triggers macOS iCloud download for a cloud-only file via brctl.
func DownloadCloudFile(path string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("brctl download is only available on macOS")
	}
	brctlPath, err := exec.LookPath("brctl")
	if err != nil {
		return fmt.Errorf("brctl not found")
	}
	return exec.Command(brctlPath, "download", path).Run()
}

// EvictCloudFile evicts the local copy of an iCloud file via brctl to free disk space.
func EvictCloudFile(path string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("brctl evict is only available on macOS")
	}
	brctlPath, err := exec.LookPath("brctl")
	if err != nil {
		return fmt.Errorf("brctl not found")
	}
	return exec.Command(brctlPath, "evict", path).Run()
}
