package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDuplicatePathFilesFoldersAndCollisions(t *testing.T) {
	dir := t.TempDir()

	// 1. Regular file duplication + collision-safe numbering
	filePath := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(filePath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	dup1, err := DuplicatePath(filePath)
	if err != nil {
		t.Fatalf("DuplicatePath(file) failed: %v", err)
	}
	if filepath.Base(dup1) != "notes (copy).txt" {
		t.Fatalf("expected 'notes (copy).txt', got %q", filepath.Base(dup1))
	}
	dup2, err := DuplicatePath(filePath)
	if err != nil {
		t.Fatalf("second DuplicatePath(file) failed: %v", err)
	}
	if filepath.Base(dup2) != "notes (copy 2).txt" {
		t.Fatalf("expected 'notes (copy 2).txt', got %q", filepath.Base(dup2))
	}

	// 2. Folder with dot in name preserves full folder name before " (copy)" and copies nested contents
	folderPath := filepath.Join(dir, "release-v1.2")
	if err := os.MkdirAll(filepath.Join(folderPath, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folderPath, "sub", "data.json"), []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dupDir, err := DuplicatePath(folderPath)
	if err != nil {
		t.Fatalf("DuplicatePath(dir) failed: %v", err)
	}
	if filepath.Base(dupDir) != "release-v1.2 (copy)" {
		t.Fatalf("expected 'release-v1.2 (copy)', got %q", filepath.Base(dupDir))
	}
	nested, err := os.ReadFile(filepath.Join(dupDir, "sub", "data.json"))
	if err != nil || string(nested) != `{"ok":true}` {
		t.Fatalf("expected nested folder contents copied, got %q (err=%v)", string(nested), err)
	}
}

func TestModelDuplicateInPlaceDoesNotTouchClipboard(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.txt")
	f2 := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(f1, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	defer m.closeWatcher()
	m.mode = modeCursor
	m.cursor = 0

	// Pre-populate internal clipboard to verify duplicate leaves it untouched
	m.clipboardMode = clipCut
	m.clipboardPaths = []string{"/some/other/file.txt"}

	// Press '=' to duplicate a.txt in place
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'='}})
	m = updated.(Model)

	if m.clipboardMode != clipCut || len(m.clipboardPaths) != 1 || m.clipboardPaths[0] != "/some/other/file.txt" {
		t.Fatalf("expected internal clipboard untouched, got mode=%v paths=%v", m.clipboardMode, m.clipboardPaths)
	}
	copyPath := filepath.Join(dir, "a (copy).txt")
	if _, err := os.Stat(copyPath); err != nil {
		t.Fatalf("expected %q created: %v", copyPath, err)
	}
	if !strings.Contains(m.statusMsg, "Duplicated") {
		t.Fatalf("expected Duplicated status, got %q", m.statusMsg)
	}
	// Cursor should jump to the newly duplicated item
	if m.entries[m.cursor].Name != "a (copy).txt" {
		t.Fatalf("expected cursor on 'a (copy).txt', got %q", m.entries[m.cursor].Name)
	}

	// Mark two items and duplicate via Alt+D
	m.marked = map[string]bool{f1: true, f2: true}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}, Alt: true})
	m = updated.(Model)
	if _, err := os.Stat(filepath.Join(dir, "a (copy 2).txt")); err != nil {
		t.Fatalf("expected a (copy 2).txt created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b (copy).txt")); err != nil {
		t.Fatalf("expected b (copy).txt created: %v", err)
	}
	if m.statusMsg != "Duplicated 2 item(s)" {
		t.Fatalf("unexpected multi-duplicate status: %q", m.statusMsg)
	}
}
