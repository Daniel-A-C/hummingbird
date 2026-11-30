package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func keyMsg(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func specialKey(t tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: t}
}

func setupTestDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	// Regular directory
	subDir := filepath.Join(root, "alpha_dir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "inside.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Regular file
	if err := os.WriteFile(filepath.Join(root, "beta.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Hidden file
	if err := os.WriteFile(filepath.Join(root, ".secret"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlink to directory
	if err := os.Symlink(subDir, filepath.Join(root, "link_to_dir")); err != nil {
		t.Fatal(err)
	}

	// Broken symlink
	if err := os.Symlink(filepath.Join(root, "does_not_exist"), filepath.Join(root, "z_broken_link")); err != nil {
		t.Fatal(err)
	}

	return root
}

func TestReadDirEntries_HiddenAndSymlinks(t *testing.T) {
	root := setupTestDir(t)

	entries, err := ReadDirEntries(root, false)
	if err != nil {
		t.Fatalf("ReadDirEntries failed: %v", err)
	}
	// Expect alpha_dir, beta.txt, link_to_dir, z_broken_link (no .secret)
	if len(entries) != 4 {
		t.Fatalf("expected 4 visible entries, got %d: %+v", len(entries), entries)
	}

	byName := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byName[e.Name] = e
	}

	if !byName["alpha_dir"].IsDir {
		t.Errorf("expected alpha_dir to be a directory")
	}
	if byName["beta.txt"].IsDir {
		t.Errorf("expected beta.txt to be a file")
	}
	if !byName["link_to_dir"].IsDir || !byName["link_to_dir"].IsSymlink {
		t.Errorf("expected link_to_dir to resolve as symlink directory, got %+v", byName["link_to_dir"])
	}
	if !byName["z_broken_link"].IsBrokenSymlink || byName["z_broken_link"].IsDir {
		t.Errorf("expected z_broken_link to be marked broken non-dir, got %+v", byName["z_broken_link"])
	}

	allEntries, err := ReadDirEntries(root, true)
	if err != nil {
		t.Fatalf("ReadDirEntries(showHidden=true) failed: %v", err)
	}
	if len(allEntries) != 5 {
		t.Fatalf("expected 5 entries with hidden enabled, got %d", len(allEntries))
	}
}

func TestModel_NavigateDirAndSymlinkAndUp(t *testing.T) {
	root := setupTestDir(t)
	m := NewModel(root, NewStyles(nil))

	// Index 0 ('a') is alpha_dir
	next, cmd := m.Update(keyMsg('a'))
	if cmd != nil {
		t.Fatalf("expected nil cmd when entering directory, got %v", cmd)
	}
	m = next.(Model)
	if m.currentDir != filepath.Join(root, "alpha_dir") {
		t.Fatalf("expected currentDir to be alpha_dir, got %s", m.currentDir)
	}

	// 'e' goes back up to root
	next, cmd = m.Update(keyMsg('e'))
	if cmd != nil {
		t.Fatalf("expected nil cmd on GoUp, got %v", cmd)
	}
	m = next.(Model)
	if m.currentDir != root {
		t.Fatalf("expected currentDir to return to %s, got %s", root, m.currentDir)
	}

	// Index 2 ('d') is link_to_dir (symlink to directory)
	next, cmd = m.Update(keyMsg('d'))
	if cmd != nil {
		t.Fatalf("expected nil cmd when entering symlinked directory, got %v", cmd)
	}
	m = next.(Model)
	if m.currentDir != filepath.Join(root, "link_to_dir") {
		t.Fatalf("expected currentDir to be link_to_dir, got %s", m.currentDir)
	}
}

func TestModel_SelectFileQuitsWithPath(t *testing.T) {
	root := setupTestDir(t)
	m := NewModel(root, NewStyles(nil))

	// Index 1 ('s') is beta.txt
	next, cmd := m.Update(keyMsg('s'))
	if cmd == nil {
		t.Fatalf("expected tea.Quit cmd when selecting a file")
	}
	m = next.(Model)
	want := filepath.Join(root, "beta.txt")
	if m.ResultPath() != want {
		t.Fatalf("expected ResultPath %q, got %q", want, m.ResultPath())
	}
}

func TestModel_TogglesAndSettingsView(t *testing.T) {
	root := setupTestDir(t)
	m := NewModel(root, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)

	// Toggle hidden with 'y'
	if m.showHidden {
		t.Fatalf("expected showHidden=false initially")
	}
	next, _ = m.Update(keyMsg('y'))
	m = next.(Model)
	if !m.showHidden || len(m.entries) != 5 {
		t.Fatalf("expected showHidden=true and 5 entries, got showHidden=%v len=%d", m.showHidden, len(m.entries))
	}

	// Toggle hints with 'u'
	viewWithHints := m.View()
	if !strings.Contains(viewWithHints, "a)") {
		t.Errorf("expected hints in View() when showHints=true")
	}
	next, _ = m.Update(keyMsg('u'))
	m = next.(Model)
	viewNoHints := m.View()
	if strings.Contains(viewNoHints, "a)") {
		t.Errorf("expected no hints in View() when showHints=false")
	}

	// Open settings with '?'
	next, _ = m.Update(keyMsg('?'))
	m = next.(Model)
	if m.view != viewSettings {
		t.Fatalf("expected viewSettings after '?'")
	}
	if !strings.Contains(m.View(), "Settings") {
		t.Errorf("expected Settings view to render title")
	}

	// Close settings with Esc
	next, cmd := m.Update(specialKey(tea.KeyEsc))
	if cmd != nil {
		t.Fatalf("expected Esc in settings to return to browse, not quit")
	}
	m = next.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected viewBrowse after Esc from settings")
	}

	// Quit from browse with 'q'
	next, cmd = m.Update(keyMsg('q'))
	if cmd == nil {
		t.Fatalf("expected tea.Quit on 'q' from browse view")
	}
	m = next.(Model)
	if m.ResultPath() != root {
		t.Fatalf("expected ResultPath to be currentDir %q on quit, got %q", root, m.ResultPath())
	}
}

func TestModel_EmptyDirRendersEmptyPlaceholder(t *testing.T) {
	emptyDir := t.TempDir()
	m := NewModel(emptyDir, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)

	if !strings.Contains(m.View(), "(empty)") {
		t.Errorf("expected empty directory view to contain '(empty)'")
	}
}
