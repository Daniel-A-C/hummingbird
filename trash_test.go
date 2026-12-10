package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTrashStorePersistenceAndPrune(t *testing.T) {
	dir := t.TempDir()
	trashDir := filepath.Join(dir, "Trash")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, "trash_history.json")

	liveFile := filepath.Join(trashDir, "keep.txt")
	if err := os.WriteFile(liveFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	staleFile := filepath.Join(trashDir, "gone.txt")

	store := NewTrashStore()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	store.Record(liveFile, filepath.Join(dir, "docs", "keep.txt"), now)
	store.Record(staleFile, filepath.Join(dir, "docs", "gone.txt"), now)

	if err := SaveTrashStore(storePath, store); err != nil {
		t.Fatalf("SaveTrashStore failed: %v", err)
	}

	loaded := LoadTrashStore(storePath)
	rec, ok := loaded.Lookup(liveFile)
	if !ok {
		t.Fatalf("expected liveFile record to be loaded")
	}
	if rec.OriginalPath != filepath.Join(dir, "docs", "keep.txt") {
		t.Fatalf("unexpected OriginalPath: %q", rec.OriginalPath)
	}

	loaded.Prune()
	if _, ok := loaded.Lookup(staleFile); ok {
		t.Fatalf("expected staleFile to be pruned")
	}
	if _, ok := loaded.Lookup(liveFile); !ok {
		t.Fatalf("expected liveFile to remain after Prune")
	}

	loaded.RemoveUnder(trashDir)
	if len(loaded.Records) != 0 {
		t.Fatalf("expected RemoveUnder to clear all records under trashDir, got %d", len(loaded.Records))
	}
}

func TestBuildSidebarPlacesIncludesTrash(t *testing.T) {
	trashDir := t.TempDir()
	places := BuildSidebarPlacesWithTrash(nil, nil, trashDir)
	found := false
	for _, pl := range places {
		if pl.Label == "Trash" && filepath.Clean(pl.Path) == filepath.Clean(trashDir) && pl.Section == "Favorites" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Trash in Favorites sidebar places, got %+v", places)
	}
}

func TestTrashPutBackAcrossSessions(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	trashDir := filepath.Join(root, "Trash")
	cfgPath := filepath.Join(root, "config", "config.toml")

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := filepath.Join(workDir, "notes.txt")
	if err := os.WriteFile(origPath, []byte("important notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Session 1: trash the file using Hummingbird
	m1 := NewModelWithConfig(workDir, DefaultConfig(), cfgPath, NewStyles(nil))
	m1.trashDir = trashDir
	m1.mode = modeCursor
	m1.cursor = 0
	m1.trashFn = func(p string) (string, error) {
		dst := filepath.Join(trashDir, filepath.Base(p))
		if err := os.Rename(p, dst); err != nil {
			return "", err
		}
		return dst, nil
	}

	updated, _ := m1.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m1 = updated.(Model)
	if m1.promptKind != promptConfirmTrash {
		t.Fatalf("expected promptConfirmTrash, got %v", m1.promptKind)
	}
	updated, _ = m1.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m1 = updated.(Model)

	trashedPath := filepath.Join(trashDir, "notes.txt")
	if _, err := os.Stat(trashedPath); err != nil {
		t.Fatalf("expected file in Trash at %q: %v", trashedPath, err)
	}
	if _, err := os.Stat(origPath); !os.IsNotExist(err) {
		t.Fatalf("expected original file removed after trash")
	}

	// Session 2: brand new Model (empty in-memory undoStack), loaded from same config dir
	m2 := NewModelWithConfig(workDir, DefaultConfig(), cfgPath, NewStyles(nil))
	m2.trashDir = trashDir
	m2.refreshSidebarPlaces()
	if len(m2.undoStack) != 0 {
		t.Fatalf("expected empty undoStack in new session")
	}

	// Press 'T' to jump to Trash
	updated, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}})
	m2 = updated.(Model)
	if !m2.isInTrash() {
		t.Fatalf("expected T to navigate into Trash, currentDir=%q", m2.currentDir)
	}
	m2.mode = modeCursor
	m2.cursor = 0

	// Status line should display ORIGIN metadata for highlighted item
	status := m2.renderStatusLine(100)
	if !strings.Contains(status, "ORIGIN") || !strings.Contains(status, "notes.txt") {
		t.Fatalf("expected ORIGIN status line for trashed item, got %q", status)
	}

	// Header should show TRASH pill
	header := m2.renderHeader(100)
	if !strings.Contains(header, "TRASH") {
		t.Fatalf("expected TRASH pill in header, got %q", header)
	}

	// Press 'R' to Put Back
	updated, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	m2 = updated.(Model)

	if _, err := os.Stat(origPath); err != nil {
		t.Fatalf("expected Put Back to restore file to %q: %v", origPath, err)
	}
	if _, err := os.Stat(trashedPath); !os.IsNotExist(err) {
		t.Fatalf("expected trashed file removed after Put Back")
	}
	if !strings.Contains(m2.statusMsg, "Put back") {
		t.Fatalf("expected Put back status message, got %q", m2.statusMsg)
	}
}

func TestTrashPutBackCollisionSafeAndUnknownOrigin(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	trashDir := filepath.Join(root, "Trash")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Collision-safe Put Back when original path already exists
	origPath := filepath.Join(workDir, "dup.txt")
	if err := os.WriteFile(origPath, []byte("newer"), 0o644); err != nil {
		t.Fatal(err)
	}
	trashedDup := filepath.Join(trashDir, "dup.txt")
	if err := os.WriteFile(trashedDup, []byte("older"), 0o644); err != nil {
		t.Fatal(err)
	}

	restored, err := RestoreTrashedItem(trashedDup, origPath)
	if err != nil {
		t.Fatalf("RestoreTrashedItem failed: %v", err)
	}
	if filepath.Clean(restored) == filepath.Clean(origPath) {
		t.Fatalf("expected collision-safe rename, overwrote %q", origPath)
	}
	gotOrig, _ := os.ReadFile(origPath)
	if string(gotOrig) != "newer" {
		t.Fatalf("expected existing file untouched, got %q", string(gotOrig))
	}
	gotRestored, _ := os.ReadFile(restored)
	if string(gotRestored) != "older" {
		t.Fatalf("expected restored file contents 'older', got %q", string(gotRestored))
	}

	// 2. Item trashed outside Hummingbird (no saved origin) prompts for destination dir
	unknownFile := filepath.Join(trashDir, "mystery.txt")
	if err := os.WriteFile(unknownFile, []byte("from finder"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(trashDir, NewStyles(nil))
	m.trashDir = trashDir
	m.prevDir = workDir
	m.mode = modeCursor
	m.cursor = 0

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	m = updated.(Model)
	if m.promptKind != promptRestoreDest {
		t.Fatalf("expected promptRestoreDest for unknown-origin item, got %v", m.promptKind)
	}
	// Press Enter to accept prefilled destination (workDir)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	restoredUnknown := filepath.Join(workDir, "mystery.txt")
	if _, err := os.Stat(restoredUnknown); err != nil {
		t.Fatalf("expected mystery.txt restored to %q: %v", restoredUnknown, err)
	}
}

func TestEmptyTrashWithConfirmationFromSidebarAndInsideTrash(t *testing.T) {
	root := t.TempDir()
	trashDir := filepath.Join(root, "Trash")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(trashDir, "a.txt")
	f2 := filepath.Join(trashDir, "b.txt")
	if err := os.WriteFile(f1, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(root, NewStyles(nil))
	m.trashDir = trashDir
	m.showSidebar = true
	m.sidebarFocused = true
	m.sidebarPlaces = []Place{
		{Label: "Home", Path: root, Section: "Favorites"},
		{Label: "Trash", Path: trashDir, Section: "Favorites"},
	}
	m.sidebarCursor = 1
	m.recordTrashedItem(f1, filepath.Join(root, "a.txt"))

	// Sidebar pane should display count badge "(2)" for Trash
	sidebarView := m.renderSidebarPane(22, 12)
	if !strings.Contains(sidebarView, "(2)") {
		t.Fatalf("expected sidebar Trash count badge (2), got:\n%s", sidebarView)
	}
	// Sidebar footer should show Empty Trash hint when Trash is selected
	footer := m.renderFooter(80)
	if !strings.Contains(footer, "Empty Trash") {
		t.Fatalf("expected Empty Trash hint in sidebar footer, got %q", footer)
	}

	// Press 'E' on Trash in sidebar -> opens confirmation prompt
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'E'}})
	m = updated.(Model)
	if m.promptKind != promptConfirmEmptyTrash {
		t.Fatalf("expected promptConfirmEmptyTrash, got %v", m.promptKind)
	}
	if cmd != nil {
		t.Fatalf("did not expect EmptyTrash to run before confirmation")
	}

	// Cancel with 'n' -> files remain untouched
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	if m.promptKind != promptNone {
		t.Fatalf("expected prompt closed after cancel")
	}
	if TrashItemCount(trashDir) != 2 {
		t.Fatalf("expected Trash items untouched after cancel")
	}

	// Trigger again and confirm with 'y'
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'E'}})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async EmptyTrash cmd after 'y' confirmation")
	}

	msg := cmd()
	updated, _ = m.Update(msg)
	m = updated.(Model)

	if TrashItemCount(trashDir) != 0 {
		t.Fatalf("expected Trash to be empty after confirmation, count=%d", TrashItemCount(trashDir))
	}
	if len(m.trashStore.Records) != 0 {
		t.Fatalf("expected trashStore records cleared after Empty Trash")
	}
	if !strings.Contains(m.statusMsg, "Emptied Trash (2 items removed)") {
		t.Fatalf("unexpected statusMsg: %q", m.statusMsg)
	}
}

func TestPermanentDeleteInsideTrash(t *testing.T) {
	trashDir := t.TempDir()
	f1 := filepath.Join(trashDir, "stale.log")
	if err := os.WriteFile(f1, []byte("log"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(trashDir, NewStyles(nil))
	m.trashDir = trashDir
	m.mode = modeCursor
	m.cursor = 0
	m.recordTrashedItem(f1, filepath.Join(t.TempDir(), "stale.log"))

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(Model)
	if m.promptKind != promptConfirmDeletePermanent {
		t.Fatalf("expected promptConfirmDeletePermanent inside Trash, got %v", m.promptKind)
	}

	// Pressing Enter should NOT permanently delete (requires explicit 'y')
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.promptKind != promptConfirmDeletePermanent {
		t.Fatalf("expected Enter to be ignored for permanent delete confirmation")
	}

	// Confirm with 'y'
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(Model)

	if _, err := os.Stat(f1); !os.IsNotExist(err) {
		t.Fatalf("expected %q to be permanently deleted", f1)
	}
	if _, ok := m.trashStore.Lookup(f1); ok {
		t.Fatalf("expected TrashStore record removed after permanent delete")
	}
	if !strings.Contains(m.statusMsg, "Permanently deleted") {
		t.Fatalf("unexpected statusMsg: %q", m.statusMsg)
	}
}
