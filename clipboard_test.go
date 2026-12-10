package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestParseSystemClipboardOutput(t *testing.T) {
	// Multiple files with duplicate entry
	filesOut := "FILE\t/Users/test/a.txt\nFILE\t/Users/test/b.png\nFILE\t/Users/test/a.txt\n"
	got := ParseSystemClipboardOutput(filesOut)
	if got.Kind != sysClipFiles || len(got.Files) != 2 {
		t.Fatalf("expected 2 deduplicated files, got %+v", got)
	}
	if got.Files[0] != "/Users/test/a.txt" || got.Files[1] != "/Users/test/b.png" {
		t.Fatalf("unexpected file paths: %+v", got.Files)
	}

	// Image output
	imgOut := "IMAGE\t.png\t/tmp/hummingbird-clip-123\n"
	gotImg := ParseSystemClipboardOutput(imgOut)
	if gotImg.Kind != sysClipImage || gotImg.ImageExt != ".png" || gotImg.ImagePath != "/tmp/hummingbird-clip-123" {
		t.Fatalf("unexpected image parse result: %+v", gotImg)
	}

	// Files take precedence over images if both lines exist
	bothOut := "FILE\t/Users/test/doc.pdf\nIMAGE\t.png\t/tmp/icon.png\n"
	gotBoth := ParseSystemClipboardOutput(bothOut)
	if gotBoth.Kind != sysClipFiles || len(gotBoth.Files) != 1 {
		t.Fatalf("expected FILE to take precedence over IMAGE, got %+v", gotBoth)
	}

	// Empty output
	if empty := ParseSystemClipboardOutput("  \n\t\n"); empty.Kind != sysClipEmpty {
		t.Fatalf("expected sysClipEmpty, got %+v", empty)
	}
}

func TestFormatClipboardImageName(t *testing.T) {
	ts := time.Date(2026, 12, 10, 15, 25, 30, 0, time.UTC)
	if got := FormatClipboardImageName(ts, "png"); got != "clipboard-2026-12-10-152530.png" {
		t.Fatalf("unexpected png name: %q", got)
	}
	if got := FormatClipboardImageName(ts, ".JPG"); got != "clipboard-2026-12-10-152530.jpg" {
		t.Fatalf("unexpected jpg name: %q", got)
	}
	if got := FormatClipboardImageName(ts, ""); got != "clipboard-2026-12-10-152530.png" {
		t.Fatalf("unexpected default name: %q", got)
	}
}

func TestCtrlVPasteFilesAndConflict(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	srcFile := filepath.Join(srcDir, "report.txt")
	if err := os.WriteFile(srcFile, []byte("from finder"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dstDir, NewStyles(nil))
	m.readSystemClipboardFn = func() (SystemClipboardContent, error) {
		return SystemClipboardContent{
			Kind:  sysClipFiles,
			Files: []string{srcFile},
		}, nil
	}

	// Press Ctrl+V in Hint mode
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async system clipboard cmd")
	}

	msg := cmd()
	updated, _ = m.Update(msg)
	m = updated.(Model)

	pastedPath := filepath.Join(dstDir, "report.txt")
	data, err := os.ReadFile(pastedPath)
	if err != nil {
		t.Fatalf("expected report.txt pasted to %q: %v", pastedPath, err)
	}
	if string(data) != "from finder" {
		t.Fatalf("unexpected pasted contents: %q", string(data))
	}
	// Original source file must remain intact (copy semantics)
	if _, err := os.Stat(srcFile); err != nil {
		t.Fatalf("expected original file to remain intact: %v", err)
	}

	// Second Ctrl+V with same file triggers conflict prompt -> press 'r' to rename
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = updated.(Model)
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if m.promptKind != promptConflict {
		t.Fatalf("expected promptConflict on duplicate paste, got %v", m.promptKind)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(Model)
	copyPath := filepath.Join(dstDir, "report (copy).txt")
	if _, err := os.Stat(copyPath); err != nil {
		t.Fatalf("expected renamed copy at %q: %v", copyPath, err)
	}
}

func TestCtrlVPasteImage(t *testing.T) {
	dstDir := t.TempDir()
	tmpFile := filepath.Join(t.TempDir(), "clip.png")
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-payload")
	if err := os.WriteFile(tmpFile, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dstDir, NewStyles(nil))
	m.readSystemClipboardFn = func() (SystemClipboardContent, error) {
		return SystemClipboardContent{
			Kind:      sysClipImage,
			ImagePath: tmpFile,
			ImageExt:  ".png",
		}, nil
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async system clipboard cmd")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	if !strings.Contains(m.statusMsg, "Pasted image") {
		t.Fatalf("expected Pasted image status, got %q (err=%q)", m.statusMsg, m.errMsg)
	}
	// Temp file should be cleaned up
	if _, err := os.Stat(tmpFile); !os.IsNotExist(err) {
		t.Fatalf("expected temp image file to be removed after paste")
	}

	entries, err := os.ReadDir(dstDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 pasted image in %q, got %d (err=%v)", dstDir, len(entries), err)
	}
	name := entries[0].Name()
	if !strings.HasPrefix(name, "clipboard-") || !strings.HasSuffix(name, ".png") {
		t.Fatalf("unexpected pasted image filename: %q", name)
	}
	gotBytes, err := os.ReadFile(filepath.Join(dstDir, name))
	if err != nil || string(gotBytes) != string(pngBytes) {
		t.Fatalf("pasted image bytes mismatch")
	}
}

func TestPasteFallbackAndEmptyAndError(t *testing.T) {
	dstDir := t.TempDir()

	// 1. Pressing 'p' with empty internal clipboard falls back to system clipboard
	m := NewModel(dstDir, NewStyles(nil))
	m.mode = modeCursor
	called := false
	m.readSystemClipboardFn = func() (SystemClipboardContent, error) {
		called = true
		return SystemClipboardContent{Kind: sysClipEmpty}, nil
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected 'p' with empty internal clipboard to check system clipboard")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if !called {
		t.Fatalf("expected readSystemClipboardFn to be called")
	}
	if m.statusMsg != "Clipboard is empty" {
		t.Fatalf("expected 'Clipboard is empty', got %q", m.statusMsg)
	}

	// 2. Pressing Ctrl+V when system clipboard is empty shows specific message
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = updated.(Model)
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if m.statusMsg != "System clipboard has no files or images" {
		t.Fatalf("unexpected empty Ctrl+V status: %q", m.statusMsg)
	}

	// 3. Error from system clipboard reader is surfaced cleanly
	m.readSystemClipboardFn = func() (SystemClipboardContent, error) {
		return SystemClipboardContent{}, errors.New("pasteboard denied")
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = updated.(Model)
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if !strings.Contains(m.errMsg, "pasteboard denied") {
		t.Fatalf("expected error message containing 'pasteboard denied', got %q", m.errMsg)
	}
}
