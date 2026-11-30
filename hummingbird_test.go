package main

import (
	"fmt"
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

	// Executable script
	if err := os.WriteFile(filepath.Join(root, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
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

func TestReadDirEntries_HiddenSymlinksAndExecutables(t *testing.T) {
	root := setupTestDir(t)

	entries, err := ReadDirEntries(root, false)
	if err != nil {
		t.Fatalf("ReadDirEntries failed: %v", err)
	}
	// Expect alpha_dir, beta.txt, link_to_dir, run.sh, z_broken_link (no .secret)
	if len(entries) != 5 {
		t.Fatalf("expected 5 visible entries, got %d: %+v", len(entries), entries)
	}

	byName := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byName[e.Name] = e
	}

	if !byName["alpha_dir"].IsDir || byName["alpha_dir"].IsExecutable {
		t.Errorf("expected alpha_dir to be a non-executable directory, got %+v", byName["alpha_dir"])
	}
	if byName["beta.txt"].IsDir || byName["beta.txt"].IsExecutable {
		t.Errorf("expected beta.txt to be a regular file, got %+v", byName["beta.txt"])
	}
	if !byName["run.sh"].IsExecutable || byName["run.sh"].DisplayName() != "run.sh*" {
		t.Errorf("expected run.sh to be executable with '*' suffix, got %+v (%q)", byName["run.sh"], byName["run.sh"].DisplayName())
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
	if len(allEntries) != 6 {
		t.Fatalf("expected 6 entries with hidden enabled, got %d", len(allEntries))
	}
	foundSecret := false
	for _, e := range allEntries {
		if e.Name == ".secret" {
			foundSecret = true
			if !e.IsHidden {
				t.Errorf("expected .secret to have IsHidden=true")
			}
		}
	}
	if !foundSecret {
		t.Errorf("expected .secret when showHidden=true")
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

func TestModel_TogglesBrowseAndSettingsViews(t *testing.T) {
	root := setupTestDir(t)
	m := NewModel(root, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Initial browse view should include header, classic a) hints, divider, and footer
	initialView := m.View()
	for _, want := range []string{"hummingbird", "HINT", "a)", "alpha_dir/", "run.sh*", "─", "e)"} {
		if !strings.Contains(initialView, want) {
			t.Errorf("expected browse view to contain %q", want)
		}
	}

	// Toggle hidden with 'y'
	next, _ = m.Update(keyMsg('y'))
	m = next.(Model)
	if !m.showHidden || len(m.entries) != 6 {
		t.Fatalf("expected showHidden=true and 6 entries, got showHidden=%v len=%d", m.showHidden, len(m.entries))
	}
	if !strings.Contains(m.View(), "HIDDEN") {
		t.Errorf("expected HIDDEN pill in header when showHidden=true")
	}

	// Toggle hints with 'u'
	next, _ = m.Update(keyMsg('u'))
	m = next.(Model)
	viewNoHints := m.View()
	if strings.Contains(viewNoHints, "a)") {
		t.Errorf("expected no a) hint in View() when showHints=false")
	}

	// Open settings with '?'
	next, _ = m.Update(keyMsg('?'))
	m = next.(Model)
	if m.view != viewSettings {
		t.Fatalf("expected viewSettings after '?'")
	}
	settingsView := m.View()
	for _, want := range []string{"Settings", "SETTINGS", "Show hidden files", "ON", "OFF"} {
		if !strings.Contains(settingsView, want) {
			t.Errorf("expected settings view to contain %q", want)
		}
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

	if !strings.Contains(m.View(), "(empty directory)") {
		t.Errorf("expected empty directory view to contain '(empty directory)'")
	}
}

func TestLayoutHelpers(t *testing.T) {
	if got := responsiveFrameWidth(120, 76, 44); got != 76 {
		t.Errorf("wide terminal: want 76, got %d", got)
	}
	if got := responsiveFrameWidth(64, 76, 44); got != 60 {
		t.Errorf("medium terminal: want 60, got %d", got)
	}
	if got := responsiveFrameWidth(30, 76, 44); got != 30 {
		t.Errorf("narrow terminal: want 30, got %d", got)
	}
	if got := truncateToWidth("verylongfilename.txt", 10); got != "verylongf…" {
		t.Errorf("truncateToWidth: want %q, got %q", "verylongf…", got)
	}
	if got := truncatePathLeft("~/Documents/programs/hummingbird", 16); got != "…ams/hummingbird" {
		t.Errorf("truncatePathLeft: want %q, got %q", "…ams/hummingbird", got)
	}
}

func setupLargeDir(t *testing.T, count int) string {
	t.Helper()
	root := t.TempDir()
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("file_%02d.txt", i)
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestModel_PaginationBracketKeysAndHintSelection(t *testing.T) {
	root := setupLargeDir(t, 45)
	m := NewModel(root, NewStyles(nil))
	// Tall terminal fits all 20 hint items per page (20 + 3 spacers = 23 lines + 11 chrome = 34+)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = next.(Model)

	if m.pageSize() != 20 {
		t.Fatalf("expected pageSize 20, got %d", m.pageSize())
	}
	if m.totalPages() != 3 {
		t.Fatalf("expected 3 pages for 45 items, got %d", m.totalPages())
	}
	if !strings.Contains(m.View(), "Page 1/3") {
		t.Errorf("expected 'Page 1/3' indicator on first page")
	}

	// '[' at page 0 stays at page 0
	next, _ = m.Update(keyMsg('['))
	m = next.(Model)
	if m.page != 0 {
		t.Fatalf("expected page to clamp at 0, got %d", m.page)
	}

	// ']' advances to page 1 (Page 2/3)
	next, _ = m.Update(keyMsg(']'))
	m = next.(Model)
	if m.page != 1 {
		t.Fatalf("expected page 1 after ']', got %d", m.page)
	}
	if !strings.Contains(m.View(), "Page 2/3") {
		t.Errorf("expected 'Page 2/3' indicator on second page")
	}

	// Selecting 'a' on page 1 picks file_20.txt
	next, cmd := m.Update(keyMsg('a'))
	if cmd == nil {
		t.Fatalf("expected tea.Quit when selecting file on page 2")
	}
	m = next.(Model)
	want := filepath.Join(root, "file_20.txt")
	if m.ResultPath() != want {
		t.Fatalf("expected ResultPath %q, got %q", want, m.ResultPath())
	}
}

func TestModel_TabToggleAndCursorModeNavigation(t *testing.T) {
	root := setupLargeDir(t, 25)
	m := NewModel(root, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = next.(Model)

	if m.mode != modeHint {
		t.Fatalf("expected initial modeHint")
	}

	// Tab switches to Cursor Mode
	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)
	if m.mode != modeCursor {
		t.Fatalf("expected modeCursor after Tab")
	}
	view := m.View()
	if !strings.Contains(view, "CURSOR") || !strings.Contains(view, "▸") {
		t.Errorf("expected CURSOR pill and '▸' marker in cursor mode")
	}

	// 'G' jumps to last entry (index 24, page 1)
	next, _ = m.Update(keyMsg('G'))
	m = next.(Model)
	if m.cursor != 24 || m.page != 1 {
		t.Fatalf("expected cursor=24 page=1 after 'G', got cursor=%d page=%d", m.cursor, m.page)
	}

	// 'g' jumps back to first entry (index 0, page 0)
	next, _ = m.Update(keyMsg('g'))
	m = next.(Model)
	if m.cursor != 0 || m.page != 0 {
		t.Fatalf("expected cursor=0 page=0 after 'g', got cursor=%d page=%d", m.cursor, m.page)
	}

	// Move down 20 times with 'j' to cross into page 1 (index 20)
	for i := 0; i < 20; i++ {
		next, _ = m.Update(keyMsg('j'))
		m = next.(Model)
	}
	if m.cursor != 20 || m.page != 1 {
		t.Fatalf("expected cursor=20 page=1 after 20x 'j', got cursor=%d page=%d", m.cursor, m.page)
	}

	// Move up 1 with 'k' crosses back to page 0 (index 19)
	next, _ = m.Update(keyMsg('k'))
	m = next.(Model)
	if m.cursor != 19 || m.page != 0 {
		t.Fatalf("expected cursor=19 page=0 after 'k', got cursor=%d page=%d", m.cursor, m.page)
	}

	// Enter opens file_19.txt and quits
	next, cmd := m.Update(specialKey(tea.KeyEnter))
	if cmd == nil {
		t.Fatalf("expected tea.Quit on Enter over file in cursor mode")
	}
	m = next.(Model)
	want := filepath.Join(root, "file_19.txt")
	if m.ResultPath() != want {
		t.Fatalf("expected ResultPath %q, got %q", want, m.ResultPath())
	}
}

func TestModel_ShortTerminalAdaptsPageSize(t *testing.T) {
	root := setupLargeDir(t, 20)
	m := NewModel(root, NewStyles(nil))
	// Height 24 => maxEntryLines = 13 => fits 11 items (11 + 2 spacers = 13)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)

	if m.pageSize() != 11 {
		t.Fatalf("expected responsive pageSize 11 on height 24, got %d", m.pageSize())
	}
	if m.totalPages() != 2 {
		t.Fatalf("expected 2 pages for 20 items at pageSize 11, got %d", m.totalPages())
	}
}
