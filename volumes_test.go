package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestIsDiskImage(t *testing.T) {
	yes := []string{"Installer.dmg", "/tmp/ubuntu.ISO", "backup.sparsebundle", "disk.img", "disc.cdr", "vol.sparseimage"}
	for _, p := range yes {
		if !IsDiskImage(p) {
			t.Errorf("expected %q to be recognized as a disk image", p)
		}
	}
	no := []string{"archive.zip", "notes.txt", "folder", ""}
	for _, p := range no {
		if IsDiskImage(p) {
			t.Errorf("did not expect %q to be recognized as a disk image", p)
		}
	}
}

func TestVolumeRootForPath(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"/Volumes/MyUSB", "/Volumes/MyUSB", true},
		{"/Volumes/MyUSB/Photos/2026", "/Volumes/MyUSB", true},
		{"/Volumes/App Installer/", "/Volumes/App Installer", true},
		{"/Volumes", "", false},
		{"/Volumes/", "", false},
		{"/Users/daniel/Downloads", "", false},
	}
	for _, tc := range tests {
		got, ok := VolumeRootForPath(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("VolumeRootForPath(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestParseHdiutilAttachOutput(t *testing.T) {
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>system-entities</key>
	<array>
		<dict>
			<key>content-hint</key>
			<string>Apple_HFS</string>
			<key>dev-entry</key>
			<string>/dev/disk4s1</string>
			<key>mount-point</key>
			<string>/Volumes/Hummingbird Installer</string>
		</dict>
	</array>
</dict>
</plist>`
	if got := ParseHdiutilAttachOutput(plist); got != "/Volumes/Hummingbird Installer" {
		t.Fatalf("plist mount point = %q, want /Volumes/Hummingbird Installer", got)
	}

	plain := "/dev/disk4          \tGUID_partition_scheme\n/dev/disk4s1        \tApple_HFS                      \t/Volumes/Ubuntu ISO\n"
	if got := ParseHdiutilAttachOutput(plain); got != "/Volumes/Ubuntu ISO" {
		t.Fatalf("plain mount point = %q, want /Volumes/Ubuntu ISO", got)
	}
}

func TestParseHdiutilInfoMounts(t *testing.T) {
	info := `================================================
image-path      : /Users/test/Downloads/App.dmg
/dev/disk5s1    Apple_HFS    /Volumes/App
================================================
image-path      : /Users/test/Downloads/Data.iso
/dev/disk6s1    CD_ROM_Mode_1    /Volumes/Data Disc
`
	mounts := ParseHdiutilInfoMounts(info)
	if !mounts["/Volumes/App"] || !mounts["/Volumes/Data Disc"] || len(mounts) != 2 {
		t.Fatalf("unexpected parsed mounts: %+v", mounts)
	}
}

func TestMountDiskImageFlow(t *testing.T) {
	dir := t.TempDir()
	mountDir := t.TempDir()
	dmgPath := filepath.Join(dir, "TestApp.dmg")
	if err := os.WriteFile(dmgPath, []byte("fake dmg"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.mode = modeCursor
	m.cursor = 0

	var mountedArg string
	m.mountImageFn = func(p string) (string, error) {
		mountedArg = p
		return mountDir, nil
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async mount tea.Cmd")
	}
	if !strings.Contains(m.statusMsg, "Mounting") {
		t.Fatalf("expected Mounting status, got %q", m.statusMsg)
	}

	msg := cmd()
	updated, _ = m.Update(msg)
	m = updated.(Model)

	if mountedArg != dmgPath {
		t.Fatalf("expected mountImageFn called with %q, got %q", dmgPath, mountedArg)
	}
	if filepath.Clean(m.currentDir) != filepath.Clean(mountDir) {
		t.Fatalf("expected Hummingbird to navigate into %q, got %q", mountDir, m.currentDir)
	}
	if !strings.Contains(m.statusMsg, "Mounted") {
		t.Fatalf("expected Mounted status, got %q", m.statusMsg)
	}
}

func TestSidebarEjectVolumeFlow(t *testing.T) {
	dir := t.TempDir()
	m := NewModel(dir, NewStyles(nil))
	m.showSidebar = true
	m.sidebarFocused = true
	m.sidebarPlaces = []Place{
		{Label: "Home", Path: dir, Section: "Favorites"},
		{Label: "MyUSB", Path: "/Volumes/MyUSB", Section: "Volumes"},
	}
	m.sidebarCursor = 1
	// Simulate user currently inside the volume being ejected
	m.currentDir = "/Volumes/MyUSB/Photos"

	var ejectedPath string
	m.ejectVolumeFn = func(p string) (bool, error) {
		ejectedPath = p
		return true, nil
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'E'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async eject tea.Cmd")
	}
	// Should have stepped out of /Volumes/MyUSB before ejecting
	if IsPathInsideDir(m.currentDir, "/Volumes/MyUSB") {
		t.Fatalf("expected Hummingbird to navigate out of /Volumes/MyUSB before eject, still in %q", m.currentDir)
	}

	msg := cmd()
	updated, _ = m.Update(msg)
	m = updated.(Model)

	if ejectedPath != "/Volumes/MyUSB" {
		t.Fatalf("expected ejectVolumeFn called with /Volumes/MyUSB, got %q", ejectedPath)
	}
	if !strings.Contains(m.statusMsg, "Detached") {
		t.Fatalf("expected Detached status, got %q", m.statusMsg)
	}
}

func TestVolumeOpErrors(t *testing.T) {
	dir := t.TempDir()
	m := NewModel(dir, NewStyles(nil))

	updated, _ := m.Update(volumeOpDoneMsg{
		op:     volumeOpMount,
		target: filepath.Join(dir, "bad.dmg"),
		err:    errors.New("corrupt image"),
	})
	m = updated.(Model)
	if !strings.Contains(m.errMsg, "Mount failed") || !strings.Contains(m.errMsg, "corrupt image") {
		t.Fatalf("unexpected mount error message: %q", m.errMsg)
	}

	updated, _ = m.Update(volumeOpDoneMsg{
		op:     volumeOpEject,
		target: "/Volumes/BusyDrive",
		err:    errors.New("resource busy"),
	})
	m = updated.(Model)
	if !strings.Contains(m.errMsg, "Eject failed") || !strings.Contains(m.errMsg, "resource busy") {
		t.Fatalf("unexpected eject error message: %q", m.errMsg)
	}
}
