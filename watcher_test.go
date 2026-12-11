package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirWatcherDetectsExternalChangesAndSwitchesDirs(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()

	w := NewDirWatcher(25 * time.Millisecond)
	defer w.Close()

	if err := w.Start(dir1); err != nil {
		t.Fatalf("DirWatcher.Start failed: %v", err)
	}

	// Create a burst of external files in dir1 -> should emit debounced event for dir1
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir1, name), []byte("hi"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	select {
	case msg := <-w.events:
		if filepath.Clean(msg.dir) != filepath.Clean(dir1) {
			t.Fatalf("expected dirChangedMsg for %q, got %q", dir1, msg.dir)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for dirChangedMsg in dir1")
	}

	// Switch watch to dir2
	if err := w.Watch(dir2); err != nil {
		t.Fatalf("DirWatcher.Watch(dir2) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "second.txt"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case msg := <-w.events:
		if filepath.Clean(msg.dir) != filepath.Clean(dir2) {
			t.Fatalf("expected dirChangedMsg for %q, got %q", dir2, msg.dir)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for dirChangedMsg in dir2")
	}

	// Close must unblock WaitCmd cleanly
	waitCmd := w.WaitCmd()
	w.Close()
	if msg := waitCmd(); msg != nil {
		t.Fatalf("expected nil from WaitCmd after Close, got %#v", msg)
	}
}

func TestModelAutoRefreshPreservesSelectionAndIgnoresStaleDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "beta.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gamma.txt"), []byte("g"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	defer m.closeWatcher()
	m.mode = modeCursor
	// Select gamma.txt (index 1)
	m.cursor = 1
	if m.entries[m.cursor].Name != "gamma.txt" {
		t.Fatalf("expected cursor on gamma.txt, got %q", m.entries[m.cursor].Name)
	}

	// Externally create alpha.txt (which sorts before beta.txt and gamma.txt!)
	if err := os.WriteFile(filepath.Join(dir, "alpha.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}

	updated, cmd := m.Update(dirChangedMsg{dir: dir})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected re-armed watcher tea.Cmd after dirChangedMsg")
	}
	if len(m.entries) != 3 {
		t.Fatalf("expected 3 entries after auto-refresh, got %d", len(m.entries))
	}
	// Cursor should still be on gamma.txt (now index 2)
	if m.entries[m.cursor].Name != "gamma.txt" {
		t.Fatalf("expected cursor preserved on gamma.txt, got %q (idx=%d)", m.entries[m.cursor].Name, m.cursor)
	}

	// Stale event for a different directory should be ignored
	if err := os.WriteFile(filepath.Join(dir, "delta.txt"), []byte("d"), 0o644); err != nil {
		t.Fatal(err)
	}
	updated, cmd = m.Update(dirChangedMsg{dir: filepath.Join(dir, "other")})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected re-armed watcher tea.Cmd even on stale event")
	}
	if len(m.entries) != 3 {
		t.Fatalf("expected stale dirChangedMsg to be ignored, got %d entries", len(m.entries))
	}
}
