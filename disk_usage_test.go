package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestVolumeFreeSpaceAndHeaderDisplay(t *testing.T) {
	dir := t.TempDir()
	free, total, err := VolumeFreeSpace(dir)
	if err != nil {
		t.Fatalf("VolumeFreeSpace failed: %v", err)
	}
	if free == 0 || total == 0 || free > total {
		t.Fatalf("unexpected volume space: free=%d total=%d", free, total)
	}

	m := NewModel(dir, NewStyles(nil))
	m.volFreeBytes = 42 * 1024 * 1024 * 1024
	loc := m.renderLocationCard(76)
	if !strings.Contains(loc, "42.0 GB free") {
		t.Fatalf("expected location card to display free space, got %q", loc)
	}
}

func TestAsyncFolderSizesCalculationAndSort(t *testing.T) {
	dir := t.TempDir()
	smallDir := filepath.Join(dir, "alpha")
	bigDir := filepath.Join(dir, "zeta")
	if err := os.MkdirAll(smallDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(smallDir, "tiny.bin"), bytes.Repeat([]byte("a"), 512), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bigDir, "huge.bin"), bytes.Repeat([]byte("b"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.mode = modeCursor
	m.sortField = sortSize
	m.sortDesc = true
	m.applySort()

	// Press 's' to compute folder sizes asynchronously
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async folder size tea.Cmd")
	}
	if !m.folderSizesLoading {
		t.Fatalf("expected folderSizesLoading=true while calculating")
	}

	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if m.folderSizesLoading {
		t.Fatalf("expected folderSizesLoading=false after completion")
	}

	// Sorted by size descending -> 'zeta' (4.0 KB) must come before 'alpha' (512 B)
	if len(m.entries) != 2 || m.entries[0].Name != "zeta" || m.entries[1].Name != "alpha" {
		t.Fatalf("expected zeta before alpha after size sort, got %+v", m.entries)
	}

	rendered := m.renderEntries(80)
	if !strings.Contains(rendered, "4.0 KB") || !strings.Contains(rendered, "512 B") {
		t.Fatalf("expected computed folder sizes in rendered list, got:\n%s", rendered)
	}
}

func TestScanDiskUsageAndCleanupViewFlow(t *testing.T) {
	root := t.TempDir()
	trashDir := t.TempDir()

	bigSub := filepath.Join(root, "assets")
	smallSub := filepath.Join(root, "docs")
	if err := os.MkdirAll(filepath.Join(bigSub, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(smallSub, 0o755); err != nil {
		t.Fatal(err)
	}

	bigFile := filepath.Join(bigSub, "nested", "video.bin")
	medFile := filepath.Join(root, "archive.bin")
	smallFile := filepath.Join(smallSub, "readme.txt")

	if err := os.WriteFile(bigFile, bytes.Repeat([]byte("x"), 8192), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(medFile, bytes.Repeat([]byte("y"), 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smallFile, bytes.Repeat([]byte("z"), 256), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Direct ScanDiskUsage check
	scan, err := ScanDiskUsage(root, 10000)
	if err != nil {
		t.Fatalf("ScanDiskUsage failed: %v", err)
	}
	if scan.TotalBytes != 8192+2048+256 {
		t.Fatalf("expected TotalBytes=%d, got %d", 8192+2048+256, scan.TotalBytes)
	}
	if len(scan.Children) != 3 || scan.Children[0].Name != "assets" || scan.Children[1].Name != "archive.bin" {
		t.Fatalf("unexpected size-sorted children: %+v", scan.Children)
	}
	if len(scan.LargestFiles) != 3 || scan.LargestFiles[0].RelPath != "assets/nested/video.bin" {
		t.Fatalf("unexpected largest files: %+v", scan.LargestFiles)
	}

	// 2. Interactive view via Ctrl+D
	m := NewModel(root, NewStyles(nil))
	m.width = 100
	m.height = 30
	m.trashDir = trashDir
	m.trashFn = func(p string) (string, error) {
		dst := filepath.Join(trashDir, filepath.Base(p))
		if err := os.Rename(p, dst); err != nil {
			return "", err
		}
		return dst, nil
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m = updated.(Model)
	if m.view != viewDiskUsage || cmd == nil {
		t.Fatalf("expected Ctrl+D to open viewDiskUsage with async scan cmd")
	}

	updated, _ = m.Update(cmd())
	m = updated.(Model)
	view := m.View()
	if !strings.Contains(view, "Disk Usage") || !strings.Contains(view, "assets/") || !strings.Contains(view, "8.0 KB") {
		t.Fatalf("unexpected Disk Usage view:\n%s", view)
	}

	// Toggle to Largest Files mode with Tab
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.diskUsage.mode != duModeLargestFiles {
		t.Fatalf("expected duModeLargestFiles after Tab")
	}
	filesView := m.View()
	if !strings.Contains(filesView, "LARGEST FILES") || !strings.Contains(filesView, "assets/nested/video.bin") {
		t.Fatalf("unexpected Largest Files view:\n%s", filesView)
	}

	// Trash the largest file (video.bin) with 'd' then 'y'
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(Model)
	if !m.diskUsage.confirmTrash {
		t.Fatalf("expected confirmTrash prompt in Disk Usage view")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(Model)

	if _, err := os.Stat(bigFile); !os.IsNotExist(err) {
		t.Fatalf("expected bigFile moved to Trash")
	}
	if !strings.Contains(m.diskUsage.statusMsg, "freed 8.0 KB") {
		t.Fatalf("expected freed status message, got %q", m.diskUsage.statusMsg)
	}
	if m.diskUsage.scan.TotalBytes != 2048+256 {
		t.Fatalf("expected TotalBytes decremented after trash, got %d", m.diskUsage.scan.TotalBytes)
	}

	// Exit back to browse view with Esc
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected Esc to return to viewBrowse")
	}
}
