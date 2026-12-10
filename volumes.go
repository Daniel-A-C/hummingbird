package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type volumeOpKind int

const (
	volumeOpMount volumeOpKind = iota
	volumeOpEject
)

type volumeOpDoneMsg struct {
	op         volumeOpKind
	target     string
	mountPoint string
	detached   bool
	err        error
}

var (
	plistMountPointRe = regexp.MustCompile(`<key>mount-point</key>\s*<string>([^<]+)</string>`)
)

// IsDiskImage reports whether path has a macOS mountable disk image extension.
func IsDiskImage(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case ".dmg", ".iso", ".img", ".cdr", ".sparseimage", ".sparsebundle":
		return true
	}
	return false
}

// VolumeRootForPath returns the "/Volumes/<Name>" root if path is a mounted
// volume or inside one. It excludes "/Volumes" itself and root symlinks.
func VolumeRootForPath(path string) (string, bool) {
	clean := filepath.Clean(strings.TrimSpace(path))
	if !strings.HasPrefix(clean, "/Volumes/") {
		return "", false
	}
	rest := strings.TrimPrefix(clean, "/Volumes/")
	if rest == "" {
		return "", false
	}
	volName := rest
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		volName = rest[:idx]
	}
	if volName == "" || volName == "." || volName == ".." {
		return "", false
	}
	root := filepath.Join("/Volumes", volName)
	if target, err := os.Readlink(root); err == nil && filepath.Clean(target) == "/" {
		return "", false
	}
	return root, true
}

// IsPathInsideDir reports whether path equals dir or is a descendant of dir.
func IsPathInsideDir(path, dir string) bool {
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	if cleanPath == cleanDir {
		return true
	}
	prefix := cleanDir
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(cleanPath, prefix)
}

// ParseHdiutilAttachOutput extracts the first mount point from `hdiutil attach -plist`
// XML output, falling back to tab-delimited `hdiutil attach` text lines.
func ParseHdiutilAttachOutput(output string) string {
	if m := plistMountPointRe.FindStringSubmatch(output); len(m) == 2 {
		mp := strings.TrimSpace(m[1])
		if mp != "" {
			return filepath.Clean(mp)
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if idx := strings.Index(line, "/Volumes/"); idx >= 0 {
			mp := strings.TrimSpace(line[idx:])
			if mp != "" {
				return filepath.Clean(mp)
			}
		}
	}
	return ""
}

// ParseHdiutilInfoMounts parses `hdiutil info` output and returns a set of
// currently mounted disk-image mount points (e.g. "/Volumes/MyApp").
func ParseHdiutilInfoMounts(output string) map[string]bool {
	mounts := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		if idx := strings.Index(line, "/Volumes/"); idx >= 0 {
			mp := strings.TrimSpace(line[idx:])
			if mp != "" {
				mounts[filepath.Clean(mp)] = true
			}
		}
	}
	return mounts
}

// MountDiskImage mounts a .dmg/.iso/.img disk image via `hdiutil attach -plist`
// and returns the resulting /Volumes mount point if available.
func MountDiskImage(imagePath string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("mounting disk images is only supported on macOS")
	}
	out, err := exec.Command("hdiutil", "attach", "-plist", imagePath).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return "", fmt.Errorf("%v: %s", err, msg)
		}
		return "", err
	}
	return ParseHdiutilAttachOutput(string(out)), nil
}

// EjectVolume unmounts a disk image via `hdiutil detach` or ejects a physical/network
// volume via `diskutil eject`. Returns detached=true when hdiutil detach was used.
func EjectVolume(volumePath string) (detached bool, err error) {
	if runtime.GOOS != "darwin" {
		return false, fmt.Errorf("ejecting volumes is only supported on macOS")
	}
	cleanVol := filepath.Clean(volumePath)

	// Check if volumePath is a mounted disk image via `hdiutil info`.
	if infoOut, infoErr := exec.Command("hdiutil", "info").Output(); infoErr == nil {
		mounts := ParseHdiutilInfoMounts(string(infoOut))
		if mounts[cleanVol] {
			out, detachErr := exec.Command("hdiutil", "detach", cleanVol).CombinedOutput()
			if detachErr == nil {
				return true, nil
			}
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				return true, fmt.Errorf("%v: %s", detachErr, msg)
			}
			return true, detachErr
		}
	}

	// Physical / external / network volume: use `diskutil eject`.
	out, ejectErr := exec.Command("diskutil", "eject", cleanVol).CombinedOutput()
	if ejectErr == nil {
		return false, nil
	}

	// Fallback: try `hdiutil detach` in case it was a disk image not matched above.
	if _, detachErr := exec.Command("hdiutil", "detach", cleanVol).CombinedOutput(); detachErr == nil {
		return true, nil
	}

	msg := strings.TrimSpace(string(out))
	if msg != "" {
		return false, fmt.Errorf("%v: %s", ejectErr, msg)
	}
	return false, ejectErr
}

func (m Model) startMountDiskImage(imagePath string) (tea.Model, tea.Cmd) {
	if !IsDiskImage(imagePath) {
		m.errMsg = fmt.Sprintf("%q is not a supported disk image", filepath.Base(imagePath))
		return m, nil
	}
	m.errMsg = ""
	m.statusMsg = fmt.Sprintf("Mounting %q…", filepath.Base(imagePath))

	mountFn := m.mountImageFn
	if mountFn == nil {
		mountFn = MountDiskImage
	}
	return m, func() tea.Msg {
		mp, err := mountFn(imagePath)
		return volumeOpDoneMsg{
			op:         volumeOpMount,
			target:     imagePath,
			mountPoint: mp,
			err:        err,
		}
	}
}

func (m Model) startEjectVolume(targetPath string) (tea.Model, tea.Cmd) {
	volRoot, ok := VolumeRootForPath(targetPath)
	if !ok {
		m.errMsg = fmt.Sprintf("%q is not an ejectable volume", filepath.Base(targetPath))
		return m, nil
	}

	// If currently browsing inside the volume being ejected, step out safely first.
	if IsPathInsideDir(m.currentDir, volRoot) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			m.navigateTo(home)
		} else {
			m.navigateTo("/")
		}
	}

	m.errMsg = ""
	m.statusMsg = fmt.Sprintf("Ejecting %q…", filepath.Base(volRoot))

	ejectFn := m.ejectVolumeFn
	if ejectFn == nil {
		ejectFn = EjectVolume
	}
	return m, func() tea.Msg {
		detached, err := ejectFn(volRoot)
		return volumeOpDoneMsg{
			op:       volumeOpEject,
			target:   volRoot,
			detached: detached,
			err:      err,
		}
	}
}

func (m Model) handleVolumeOpDone(msg volumeOpDoneMsg) (tea.Model, tea.Cmd) {
	m.refreshSidebarPlaces()

	switch msg.op {
	case volumeOpMount:
		if msg.err != nil {
			m.errMsg = fmt.Sprintf("Mount failed for %q: %v", filepath.Base(msg.target), msg.err)
			return m, nil
		}
		m.errMsg = ""
		if msg.mountPoint != "" {
			if info, err := os.Stat(msg.mountPoint); err == nil && info.IsDir() {
				m.navigateTo(msg.mountPoint)
			}
			m.statusMsg = fmt.Sprintf("Mounted %q → %s", filepath.Base(msg.target), msg.mountPoint)
		} else {
			m.reloadDir()
			m.statusMsg = fmt.Sprintf("Mounted %q", filepath.Base(msg.target))
		}
		return m, nil

	case volumeOpEject:
		if msg.err != nil {
			m.errMsg = fmt.Sprintf("Eject failed for %q: %v", filepath.Base(msg.target), msg.err)
			return m, nil
		}
		m.errMsg = ""
		m.reloadDir()
		verb := "Ejected"
		if msg.detached {
			verb = "Detached"
		}
		m.statusMsg = fmt.Sprintf("%s %q", verb, filepath.Base(msg.target))
		return m, nil
	}
	return m, nil
}
