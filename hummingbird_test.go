package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

	// Folders-first default: index 0 ('a') is alpha_dir, index 1 ('s') is link_to_dir
	next, cmd = m.Update(keyMsg('s'))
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

	// Folders-first default: alpha_dir (a), link_to_dir (s), beta.txt (d)
	next, cmd := m.Update(keyMsg('d'))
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

	// 'u' in browse mode should no longer toggle hints on the fly
	next, _ = m.Update(keyMsg('u'))
	m = next.(Model)
	if !m.showHints {
		t.Errorf("expected 'u' in browse mode to leave showHints unchanged")
	}

	// Open settings with '?'
	next, _ = m.Update(keyMsg('?'))
	m = next.(Model)
	if m.view != viewSettings {
		t.Fatalf("expected viewSettings after '?'")
	}

	// Toggle hints with 'u' inside Settings
	next, _ = m.Update(keyMsg('u'))
	m = next.(Model)
	if m.showHints {
		t.Errorf("expected 'u' inside Settings to toggle showHints=false")
	}

	settingsView := m.View()
	for _, want := range []string{"Settings", "SETTINGS", "Show hidden files", "ON", "OFF"} {
		if !strings.Contains(settingsView, want) {
			t.Errorf("expected settings view to contain %q", want)
		}
	}

	// Close settings with Esc and confirm hints are hidden in browse view
	next, cmd := m.Update(specialKey(tea.KeyEsc))
	if cmd != nil {
		t.Fatalf("expected Esc in settings to return to browse, not quit")
	}
	m = next.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected viewBrowse after Esc from settings")
	}
	if strings.Contains(m.View(), "a)") {
		t.Errorf("expected no a) hint in View() when showHints=false")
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

func TestFormatHelpers(t *testing.T) {
	if got := FormatSize(0, true); got != "--" {
		t.Errorf("dir size: want '--', got %q", got)
	}
	if got := FormatSize(512, false); got != "512 B" {
		t.Errorf("bytes: want '512 B', got %q", got)
	}
	if got := FormatSize(1536, false); got != "1.5 KB" {
		t.Errorf("KB: want '1.5 KB', got %q", got)
	}
	if got := FormatSize(2*1024*1024, false); got != "2.0 MB" {
		t.Errorf("MB: want '2.0 MB', got %q", got)
	}

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if got := FormatRelativeTime(now.Add(-20*time.Second), now); got != "now" {
		t.Errorf("seconds ago: want 'now', got %q", got)
	}
	if got := FormatRelativeTime(now.Add(-15*time.Minute), now); got != "15m" {
		t.Errorf("minutes ago: want '15m', got %q", got)
	}
	if got := FormatRelativeTime(now.Add(-5*time.Hour), now); got != "5h" {
		t.Errorf("hours ago: want '5h', got %q", got)
	}
	if got := FormatRelativeTime(now.Add(-4*24*time.Hour), now); got != "4d" {
		t.Errorf("days ago: want '4d', got %q", got)
	}
	if got := FormatRelativeTime(now.Add(-60*24*time.Hour), now); got != "Oct 04" {
		t.Errorf("months ago: want 'Oct 04', got %q", got)
	}
	if got := FormatRelativeTime(now.Add(-400*24*time.Hour), now); got != "2025" {
		t.Errorf("years ago: want '2025', got %q", got)
	}
}

func TestSortingAndIcons(t *testing.T) {
	now := time.Now()
	entries := []Entry{
		{Name: "b.txt", Ext: "txt", Size: 500, ModTime: now.Add(-2 * time.Hour)},
		{Name: "z_dir", IsDir: true, ModTime: now.Add(-10 * time.Hour)},
		{Name: "a.go", Ext: "go", Size: 2048, ModTime: now.Add(-5 * time.Minute)},
	}

	// Default: Name asc, folders first
	SortEntries(entries, sortName, false, true)
	if entries[0].Name != "z_dir" || entries[1].Name != "a.go" || entries[2].Name != "b.txt" {
		t.Fatalf("folders-first name sort failed: %+v", entries)
	}

	// Folders-first off, Size desc
	SortEntries(entries, sortSize, true, false)
	if entries[0].Name != "a.go" || entries[1].Name != "b.txt" {
		t.Fatalf("size desc sort failed: %+v", entries)
	}

	// Modified desc, folders first
	SortEntries(entries, sortModified, true, true)
	if entries[0].Name != "z_dir" || entries[1].Name != "a.go" || entries[2].Name != "b.txt" {
		t.Fatalf("modified desc sort failed: %+v", entries)
	}

	// Kind asc, folders first
	SortEntries(entries, sortKind, false, true)
	if entries[0].Name != "z_dir" || entries[1].Name != "a.go" || entries[2].Name != "b.txt" {
		t.Fatalf("kind asc sort failed: %+v", entries)
	}

	// Icons
	if got := entries[0].Icon(iconsASCII); got != "▪" {
		t.Errorf("ASCII dir icon: want '▪', got %q", got)
	}
	if got := entries[1].Icon(iconsNerd); got == "" {
		t.Errorf("Nerd Go icon should be non-empty")
	}
}

func TestModel_SortCycleIconsAndNavigationHistory(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "dirA")
	dirB := filepath.Join(root, "dirB")
	if err := os.Mkdir(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "small.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(root, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Header shows sort pill and metadata column renders file size
	view := m.View()
	if !strings.Contains(view, "Name ↑") || !strings.Contains(view, "2 B") {
		t.Errorf("expected 'Name ↑' sort pill and '2 B' size metadata in view")
	}

	// 'o' cycles to Modified (default desc)
	next, _ = m.Update(keyMsg('o'))
	m = next.(Model)
	if m.sortField != sortModified || !m.sortDesc {
		t.Fatalf("expected sortModified desc after 'o', got field=%v desc=%v", m.sortField, m.sortDesc)
	}

	// 'r' flips direction to asc
	next, _ = m.Update(keyMsg('r'))
	m = next.(Model)
	if m.sortDesc {
		t.Fatalf("expected sortDesc=false after 'r'")
	}

	// 't' toggles foldersFirst off
	next, _ = m.Update(keyMsg('t'))
	m = next.(Model)
	if m.foldersFirst {
		t.Fatalf("expected foldersFirst=false after 't'")
	}

	// 'i' cycles icons OFF -> ASCII -> NERD
	next, _ = m.Update(keyMsg('i'))
	m = next.(Model)
	if m.iconMode != iconsASCII {
		t.Fatalf("expected iconsASCII after 'i', got %v", m.iconMode)
	}
	if !strings.Contains(m.View(), "▪") {
		t.Errorf("expected ASCII dir icon '▪' in view")
	}

	// Navigate: root -> dirA -> back (<) -> forward (>) -> prev (-)
	m.navigateTo(dirA)
	if m.currentDir != dirA {
		t.Fatalf("expected dirA, got %s", m.currentDir)
	}
	m.navigateTo(dirB)
	if m.currentDir != dirB {
		t.Fatalf("expected dirB, got %s", m.currentDir)
	}

	// '<' goes back to dirA
	next, _ = m.Update(keyMsg('<'))
	m = next.(Model)
	if m.currentDir != dirA {
		t.Fatalf("expected '<' to go back to dirA, got %s", m.currentDir)
	}

	// '>' goes forward to dirB
	next, _ = m.Update(keyMsg('>'))
	m = next.(Model)
	if m.currentDir != dirB {
		t.Fatalf("expected '>' to go forward to dirB, got %s", m.currentDir)
	}

	// '-' jumps to previous directory (dirA)
	next, _ = m.Update(keyMsg('-'))
	m = next.(Model)
	if m.currentDir != dirA {
		t.Fatalf("expected '-' to jump to prevDir dirA, got %s", m.currentDir)
	}

	// '~' jumps to Home directory
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		next, _ = m.Update(keyMsg('~'))
		m = next.(Model)
		if m.currentDir != home {
			t.Fatalf("expected '~' to jump to home %s, got %s", home, m.currentDir)
		}
	}
}

func TestConfig_LoadSaveRoundTrip(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "hummingbird", "config.toml")

	// Missing file returns defaults without error
	def, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig on missing file returned error: %v", err)
	}
	if !def.ShowHints || !def.FoldersFirst || def.SortBy != "name" || def.Icons != "off" {
		t.Fatalf("unexpected default config: %+v", def)
	}

	want := Config{
		ShowHidden:   true,
		ShowHints:    false,
		FoldersFirst: false,
		SortBy:       "modified",
		SortDesc:     true,
		Icons:        "nerd",
		Editor:       "nvim",
		PreviewPane:  true,
		Bookmarks:    []string{"~/code", "~/Downloads"},
	}
	if err := SaveConfig(cfgPath, want); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	got, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if got.ShowHidden != want.ShowHidden ||
		got.ShowHints != want.ShowHints ||
		got.FoldersFirst != want.FoldersFirst ||
		got.SortBy != want.SortBy ||
		got.SortDesc != want.SortDesc ||
		got.Icons != want.Icons ||
		got.Editor != want.Editor ||
		got.PreviewPane != want.PreviewPane ||
		len(got.Bookmarks) != len(want.Bookmarks) {
		t.Fatalf("config round-trip mismatch:\nwant: %+v\ngot:  %+v", want, got)
	}
}

func TestModel_InteractiveSettingsPersistsAndResets(t *testing.T) {
	root := setupTestDir(t)
	cfgPath := filepath.Join(t.TempDir(), "config.toml")

	cfg := DefaultConfig()
	cfg.Editor = "hx"
	m := NewModelWithConfig(root, cfg, cfgPath, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Open settings
	next, _ = m.Update(keyMsg('?'))
	m = next.(Model)

	// Move cursor down once (row 1: Show key hints) and press Enter to toggle off
	next, _ = m.Update(keyMsg('j'))
	m = next.(Model)
	if m.settingsCursor != 1 {
		t.Fatalf("expected settingsCursor=1, got %d", m.settingsCursor)
	}
	next, _ = m.Update(specialKey(tea.KeyEnter))
	m = next.(Model)
	if m.showHints {
		t.Fatalf("expected showHints=false after Enter on row 1")
	}

	// Verify live persistence to disk AND preservation of Editor field
	saved, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig after settings change failed: %v", err)
	}
	if saved.ShowHints {
		t.Errorf("expected persisted show_hints=false")
	}
	if saved.Editor != "hx" {
		t.Errorf("expected persisted editor to remain 'hx', got %q", saved.Editor)
	}

	// 'R' resets settings to defaults and persists
	next, _ = m.Update(keyMsg('R'))
	m = next.(Model)
	if !m.showHints {
		t.Fatalf("expected showHints=true after 'R' reset")
	}
	saved, err = LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig after reset failed: %v", err)
	}
	if !saved.ShowHints {
		t.Errorf("expected persisted show_hints=true after reset")
	}
}

func TestFileOps_StemCreateRenameAndBulkSwap(t *testing.T) {
	if got := RenameStemLen("report.pdf", false); got != 6 {
		t.Errorf("report.pdf stem len: want 6, got %d", got)
	}
	if got := RenameStemLen("archive.tar.gz", false); got != 11 {
		t.Errorf("archive.tar.gz stem len: want 11, got %d", got)
	}
	if got := RenameStemLen(".gitignore", false); got != 10 {
		t.Errorf(".gitignore stem len: want 10, got %d", got)
	}
	if got := RenameStemLen("v1.0", true); got != 4 {
		t.Errorf("dir v1.0 stem len: want 4, got %d", got)
	}

	root := t.TempDir()

	// Create nested file
	createdFile, err := CreatePath(root, "src/ui/button.go", false)
	if err != nil {
		t.Fatalf("CreatePath nested file failed: %v", err)
	}
	if info, err := os.Stat(createdFile); err != nil || info.IsDir() {
		t.Fatalf("expected regular file at %s", createdFile)
	}

	// Duplicate file fails safely
	if _, err := CreatePath(root, "src/ui/button.go", false); err == nil {
		t.Errorf("expected error when creating existing file")
	}

	// Create nested dir via trailing slash
	createdDir, err := CreatePath(root, "docs/api/", false)
	if err != nil {
		t.Fatalf("CreatePath nested dir failed: %v", err)
	}
	if info, err := os.Stat(createdDir); err != nil || !info.IsDir() {
		t.Fatalf("expected directory at %s", createdDir)
	}

	// Single rename
	renamed, err := RenamePath(createdFile, "btn.go")
	if err != nil {
		t.Fatalf("RenamePath failed: %v", err)
	}
	if filepath.Base(renamed) != "btn.go" {
		t.Fatalf("expected renamed base 'btn.go', got %q", filepath.Base(renamed))
	}

	// Bulk rename cyclic swap (a.txt <-> b.txt)
	swapDir := t.TempDir()
	pathA := filepath.Join(swapDir, "a.txt")
	pathB := filepath.Join(swapDir, "b.txt")
	if err := os.WriteFile(pathA, []byte("AAA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, []byte("BBB"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadDirEntries(swapDir, false)
	if err != nil {
		t.Fatal(err)
	}
	ops, err := PlanBulkRenames(swapDir, entries, []string{"b.txt", "a.txt"})
	if err != nil {
		t.Fatalf("PlanBulkRenames failed: %v", err)
	}
	if err := ApplyBulkRenames(ops); err != nil {
		t.Fatalf("ApplyBulkRenames swap failed: %v", err)
	}
	dataA, _ := os.ReadFile(pathA)
	dataB, _ := os.ReadFile(pathB)
	if string(dataA) != "BBB" || string(dataB) != "AAA" {
		t.Fatalf("expected swapped contents, got a=%q b=%q", string(dataA), string(dataB))
	}

	// Line count mismatch aborts safely
	if _, err := PlanBulkRenames(swapDir, entries, []string{"only_one.txt"}); err == nil {
		t.Errorf("expected error on bulk rename line count mismatch")
	}
}

func typeString(m Model, s string) Model {
	for _, r := range s {
		next, _ := m.Update(keyMsg(r))
		m = next.(Model)
	}
	return m
}

func TestModel_CursorModeFileOpsPrompts(t *testing.T) {
	root := setupTestDir(t)
	m := NewModel(root, NewStyles(nil))
	trashDir := t.TempDir()
	var trashed []string
	m.trashFn = func(p string) (string, error) {
		trashed = append(trashed, p)
		dst := filepath.Join(trashDir, filepath.Base(p))
		return dst, os.Rename(p, dst)
	}

	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Switch to Cursor Mode
	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)

	// 'n' creates a new nested file
	next, _ = m.Update(keyMsg('n'))
	m = next.(Model)
	if m.promptKind != promptNewFile {
		t.Fatalf("expected promptNewFile after 'n'")
	}
	m = typeString(m, "notes/todo.md")
	next, _ = m.Update(specialKey(tea.KeyEnter))
	m = next.(Model)
	if _, err := os.Stat(filepath.Join(root, "notes/todo.md")); err != nil {
		t.Fatalf("expected notes/todo.md to be created: %v", err)
	}

	// Select beta.txt and press 'c' to rename with cursor before ".txt"
	m.selectEntryByPath(filepath.Join(root, "beta.txt"))
	next, _ = m.Update(keyMsg('c'))
	m = next.(Model)
	if m.promptKind != promptRename || m.promptPos != 4 {
		t.Fatalf("expected promptRename with cursor at 4 (before .txt), got kind=%v pos=%d", m.promptKind, m.promptPos)
	}
	m = typeString(m, "_v2")
	next, _ = m.Update(specialKey(tea.KeyEnter))
	m = next.(Model)
	renamedPath := filepath.Join(root, "beta_v2.txt")
	if _, err := os.Stat(renamedPath); err != nil {
		t.Fatalf("expected beta_v2.txt to exist after inline rename: %v", err)
	}

	// Press 'd' to confirm Trash, then 'n' to cancel
	m.selectEntryByPath(renamedPath)
	next, _ = m.Update(keyMsg('d'))
	m = next.(Model)
	if m.promptKind != promptConfirmTrash {
		t.Fatalf("expected promptConfirmTrash after 'd'")
	}
	next, _ = m.Update(keyMsg('n'))
	m = next.(Model)
	if len(trashed) != 0 {
		t.Fatalf("expected cancel to not trash file")
	}

	// Press 'd' then 'y' to move to Trash
	next, _ = m.Update(keyMsg('d'))
	m = next.(Model)
	next, _ = m.Update(keyMsg('y'))
	m = next.(Model)
	if len(trashed) != 1 || trashed[0] != renamedPath {
		t.Fatalf("expected %q to be trashed, got %v", renamedPath, trashed)
	}

	// 'u' undoes the Trash operation and restores beta_v2.txt!
	next, _ = m.Update(keyMsg('u'))
	m = next.(Model)
	if _, err := os.Stat(renamedPath); err != nil {
		t.Fatalf("expected 'u' undo to restore %q: %v", renamedPath, err)
	}
}

func TestModel_MultiSelectCopyCutPasteConflictsAndUndo(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(srcDir, "one.txt"), []byte("111"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "two.txt"), []byte("222"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pre-populate a conflicting file in dstDir
	if err := os.WriteFile(filepath.Join(dstDir, "one.txt"), []byte("OLD"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(srcDir, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Switch to Cursor Mode and mark both files with Space
	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)
	next, _ = m.Update(specialKey(tea.KeySpace))
	m = next.(Model)
	next, _ = m.Update(specialKey(tea.KeySpace))
	m = next.(Model)
	if len(m.marked) != 2 {
		t.Fatalf("expected 2 marked files, got %d", len(m.marked))
	}

	// 'Y' yanks (copies) both into clipboard queue
	next, _ = m.Update(keyMsg('Y'))
	m = next.(Model)
	if m.clipboardMode != clipCopy || len(m.clipboardPaths) != 2 {
		t.Fatalf("expected clipCopy with 2 paths, got mode=%v len=%d", m.clipboardMode, len(m.clipboardPaths))
	}
	if !strings.Contains(m.View(), "COPY 2") {
		t.Errorf("expected 'COPY 2' pill in header")
	}

	// Navigate to dstDir and press 'p' -> hits conflict on one.txt
	m.navigateTo(dstDir)
	next, _ = m.Update(keyMsg('p'))
	m = next.(Model)
	if m.promptKind != promptConflict {
		t.Fatalf("expected promptConflict on existing one.txt, got %v", m.promptKind)
	}

	// Choose 'r' (auto-rename) -> creates "one (copy).txt" and finishes copying two.txt
	next, _ = m.Update(keyMsg('r'))
	m = next.(Model)
	if m.promptKind != promptNone {
		t.Fatalf("expected paste to finish after resolving conflict, got prompt=%v", m.promptKind)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "one (copy).txt")); err != nil {
		t.Fatalf("expected 'one (copy).txt' to be created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "two.txt")); err != nil {
		t.Fatalf("expected 'two.txt' to be copied: %v", err)
	}
	// Original one.txt in dstDir should remain untouched
	origData, _ := os.ReadFile(filepath.Join(dstDir, "one.txt"))
	if string(origData) != "OLD" {
		t.Fatalf("expected original one.txt to remain 'OLD', got %q", string(origData))
	}

	// Cut two.txt from srcDir -> dstDir (conflict -> 'o' overwrite) -> 'u' undo restores it to srcDir
	m.navigateTo(srcDir)
	m.selectEntryByPath(filepath.Join(srcDir, "two.txt"))
	next, _ = m.Update(keyMsg('x'))
	m = next.(Model)
	m.navigateTo(dstDir)
	next, _ = m.Update(keyMsg('p'))
	m = next.(Model)
	if m.promptKind != promptConflict {
		t.Fatalf("expected promptConflict when moving two.txt over existing two.txt")
	}
	next, _ = m.Update(keyMsg('o'))
	m = next.(Model)
	if _, err := os.Stat(filepath.Join(srcDir, "two.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected srcDir/two.txt to be moved away")
	}

	// Undo move restores two.txt back to srcDir
	next, _ = m.Update(keyMsg('u'))
	m = next.(Model)
	if _, err := os.Stat(filepath.Join(srcDir, "two.txt")); err != nil {
		t.Fatalf("expected undo to restore srcDir/two.txt: %v", err)
	}
}

func TestArchives_ZipAndTarGzRoundTrip(t *testing.T) {
	srcDir := t.TempDir()
	sub := filepath.Join(srcDir, "pkg")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "hello.txt"), []byte("archive-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	// .zip round-trip
	zipPath := filepath.Join(srcDir, "bundle.zip")
	if err := CompressArchive(zipPath, []string{sub}); err != nil {
		t.Fatalf("CompressArchive zip failed: %v", err)
	}
	zipOut := t.TempDir()
	n, err := ExtractArchive(zipPath, zipOut)
	if err != nil || n != 1 {
		t.Fatalf("ExtractArchive zip failed: n=%d err=%v", n, err)
	}
	gotZip, _ := os.ReadFile(filepath.Join(zipOut, "pkg", "hello.txt"))
	if string(gotZip) != "archive-data" {
		t.Fatalf("zip content mismatch: %q", string(gotZip))
	}

	// .tar.gz round-trip
	tgzPath := filepath.Join(srcDir, "bundle.tar.gz")
	if err := CompressArchive(tgzPath, []string{sub}); err != nil {
		t.Fatalf("CompressArchive tar.gz failed: %v", err)
	}
	tgzOut := t.TempDir()
	n, err = ExtractArchive(tgzPath, tgzOut)
	if err != nil || n != 1 {
		t.Fatalf("ExtractArchive tar.gz failed: n=%d err=%v", n, err)
	}
	gotTgz, _ := os.ReadFile(filepath.Join(tgzOut, "pkg", "hello.txt"))
	if string(gotTgz) != "archive-data" {
		t.Fatalf("tar.gz content mismatch: %q", string(gotTgz))
	}
}

func TestSearch_LiveFilterReassignsHints(t *testing.T) {
	root := setupTestDir(t)
	m := NewModel(root, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Press '/' (since <20 items, opens live filter directly in Hint Mode)
	next, _ = m.Update(keyMsg('/'))
	m = next.(Model)
	if m.promptKind != promptFilter {
		t.Fatalf("expected promptFilter after '/', got %v", m.promptKind)
	}

	// Type "beta" -> live filters to only beta.txt
	m = typeString(m, "beta")
	if len(m.entries) != 1 || m.entries[0].Name != "beta.txt" {
		t.Fatalf("expected live filter to narrow to [beta.txt], got %+v", m.entries)
	}

	// Enter locks filter and returns to Hint Mode with FILTER pill
	next, _ = m.Update(specialKey(tea.KeyEnter))
	m = next.(Model)
	if m.promptKind != promptNone || m.filterQuery != "beta" {
		t.Fatalf("expected locked filter 'beta'")
	}
	if !strings.Contains(m.View(), "FILTER: beta") {
		t.Errorf("expected FILTER pill in header")
	}

	// Pressing 'a' now selects beta.txt directly!
	next, cmd := m.Update(keyMsg('a'))
	if cmd == nil {
		t.Fatalf("expected tea.Quit when pressing 'a' on filtered beta.txt")
	}
	m = next.(Model)
	if m.ResultPath() != filepath.Join(root, "beta.txt") {
		t.Fatalf("expected ResultPath beta.txt, got %q", m.ResultPath())
	}
}

func TestSearch_FuzzyFindGitignoreAndGrepLineJump(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored_dir/\n*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "ignored_dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored_dir", "secret.txt"), []byte("needle_ignored"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(root, "src", "engine.go")
	if err := os.WriteFile(targetFile, []byte("package main\n\n// needle_token here\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// WalkFiles respects .gitignore by default
	walked := WalkFiles(root, true, false, 100)
	for _, r := range walked {
		if strings.Contains(r.RelPath, "ignored_dir") {
			t.Fatalf("expected ignored_dir to be skipped when respectGitignore=true, got %+v", r)
		}
	}

	// WalkFiles includes ignored_dir when respectGitignore=false
	walkedAll := WalkFiles(root, false, false, 100)
	foundIgnored := false
	for _, r := range walkedAll {
		if strings.HasSuffix(r.RelPath, "secret.txt") {
			foundIgnored = true
		}
	}
	if !foundIgnored {
		t.Fatalf("expected secret.txt to appear when respectGitignore=false")
	}

	// Pure-Go grep finds needle_token at line 3
	grepHits := grepPureGo(root, "needle_token", true, false, 50)
	if len(grepHits) != 1 || grepHits[0].Line != 3 {
		t.Fatalf("expected 1 grep hit at line 3, got %+v", grepHits)
	}

	// Interactive Ctrl+G search modal -> type needle_token -> Enter quits with path:3
	m := NewModel(root, NewStyles(nil))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	next, _ = m.Update(specialKey(tea.KeyCtrlG))
	m = next.(Model)
	if m.view != viewSearch || m.searchMode != searchGrep {
		t.Fatalf("expected grep search view after Ctrl+G")
	}
	m = typeString(m, "needle_token")
	if len(m.searchResults) != 1 {
		t.Fatalf("expected 1 grep search result, got %d", len(m.searchResults))
	}
	next, cmd := m.Update(specialKey(tea.KeyEnter))
	if cmd == nil {
		t.Fatalf("expected tea.Quit on Enter over grep match")
	}
	m = next.(Model)
	want := targetFile + ":3"
	if m.ResultPath() != want {
		t.Fatalf("expected ResultPath %q, got %q", want, m.ResultPath())
	}
}

func TestSpotlight_BuildArgsAndModalFlow(t *testing.T) {
	// Plain query passes straight through
	args, ok := BuildSpotlightArgs("annual report", "")
	if !ok || len(args) != 1 || args[0] != "annual report" {
		t.Fatalf("plain spotlight args mismatch: ok=%v args=%v", ok, args)
	}

	// Structured kind: + tag: + text + scopeDir
	args, ok = BuildSpotlightArgs("kind:pdf tag:Work budget", "/Users/me/Docs")
	if !ok || len(args) != 3 || args[0] != "-onlyin" || args[1] != "/Users/me/Docs" {
		t.Fatalf("scoped spotlight args mismatch: ok=%v args=%v", ok, args)
	}
	pred := args[2]
	for _, want := range []string{`com.adobe.pdf`, `kMDItemUserTags == "*Work*"cd`, `budget`} {
		if !strings.Contains(pred, want) {
			t.Errorf("expected Spotlight predicate %q to contain %q", pred, want)
		}
	}

	// Modal flow with injectable spotlightFn
	root := t.TempDir()
	hitPath := filepath.Join(root, "report.pdf")
	if err := os.WriteFile(hitPath, []byte("%PDF"), 0o644); err != nil {
		t.Fatal(err)
	}

	var lastScope string
	m := NewModel(root, NewStyles(nil))
	m.spotlightFn = func(query, scopeDir string) ([]SearchResult, error) {
		lastScope = scopeDir
		return []SearchResult{{Path: hitPath, RelPath: "~/report.pdf"}}, nil
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Open Spotlight with Ctrl+S
	next, _ = m.Update(specialKey(tea.KeyCtrlS))
	m = next.(Model)
	if m.view != viewSearch || m.searchMode != searchSpotlight {
		t.Fatalf("expected searchSpotlight view after Ctrl+S")
	}

	// Type query -> system-wide scope ("")
	m = typeString(m, "kind:pdf")
	if lastScope != "" {
		t.Fatalf("expected initial system-wide scope \"\", got %q", lastScope)
	}
	view := m.View()
	if !strings.Contains(view, "SPOTLIGHT") || !strings.Contains(view, "SCOPE: ALL") {
		t.Errorf("expected SPOTLIGHT and SCOPE: ALL pills in header")
	}

	// Tab switches to current-dir scope
	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)
	if !m.searchScopeDirOnly || lastScope != root {
		t.Fatalf("expected Tab to switch to dir scope %q, got scopeDirOnly=%v lastScope=%q", root, m.searchScopeDirOnly, lastScope)
	}
	if !strings.Contains(m.View(), "SCOPE: DIR") {
		t.Errorf("expected SCOPE: DIR pill after Tab")
	}

	// Stale async result with outdated seq is ignored
	next, _ = m.Update(spotlightResultsMsg{seq: m.searchSeq - 1, results: nil})
	m = next.(Model)
	if len(m.searchResults) != 1 {
		t.Fatalf("expected stale spotlightResultsMsg to be ignored")
	}

	// Enter selects report.pdf and quits
	next, cmd := m.Update(specialKey(tea.KeyEnter))
	if cmd == nil {
		t.Fatalf("expected tea.Quit on Enter in Spotlight modal")
	}
	m = next.(Model)
	if m.ResultPath() != hitPath {
		t.Fatalf("expected ResultPath %q, got %q", hitPath, m.ResultPath())
	}
}

func TestPreview_DirCodeArchiveAndInspector(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "pkg")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	goFile := filepath.Join(sub, "main.go")
	if err := os.WriteFile(goFile, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	zipFile := filepath.Join(root, "code.zip")
	if err := CompressArchive(zipFile, []string{sub}); err != nil {
		t.Fatal(err)
	}

	// Directory preview
	dirPv := GeneratePreview(Entry{Name: "pkg", Path: sub, IsDir: true}, 10, 40)
	if !strings.Contains(dirPv.Kind, "Directory (1 items)") || len(dirPv.Lines) == 0 || !strings.Contains(dirPv.Lines[0], "main.go") {
		t.Fatalf("unexpected directory preview: %+v", dirPv)
	}

	// Code preview
	codePv := GeneratePreview(Entry{Name: "main.go", Path: goFile, Ext: "go"}, 10, 40)
	if codePv.Kind != "GO File" || len(codePv.Lines) < 2 {
		t.Fatalf("unexpected code preview: %+v", codePv)
	}

	// Archive preview
	arcPv := GeneratePreview(Entry{Name: "code.zip", Path: zipFile, Ext: "zip"}, 10, 40)
	if !strings.Contains(arcPv.Kind, "Archive") || len(arcPv.Lines) == 0 {
		t.Fatalf("unexpected archive preview: %+v", arcPv)
	}

	// CalcDirSize
	totalBytes, fileCount := CalcDirSize(sub)
	if fileCount != 1 || totalBytes == 0 {
		t.Fatalf("unexpected CalcDirSize: bytes=%d files=%d", totalBytes, fileCount)
	}

	// Interactive Miller columns (P), Quick Look (w), and Inspector (I)
	m := NewModel(root, NewStyles(nil))
	var qlPath string
	m.quickLookFn = func(p string) error {
		qlPath = p
		return nil
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m = next.(Model)

	// 'P' toggles Miller columns + live preview
	next, _ = m.Update(keyMsg('P'))
	m = next.(Model)
	if !m.previewPane {
		t.Fatalf("expected previewPane=true after 'P'")
	}
	millerView := m.View()
	if !strings.Contains(millerView, "PREVIEW") || !strings.Contains(millerView, "main.go") {
		t.Errorf("expected PREVIEW pill and pkg's main.go preview in Miller view")
	}

	// 'w' triggers Quick Look on active entry
	next, _ = m.Update(keyMsg('w'))
	m = next.(Model)
	if qlPath != sub {
		t.Fatalf("expected Quick Look on %q, got %q", sub, qlPath)
	}

	// 'I' opens Inspector modal and returns async dirSize cmd for pkg/
	next, cmd := m.Update(keyMsg('I'))
	m = next.(Model)
	if m.view != viewInspector {
		t.Fatalf("expected viewInspector after 'I'")
	}
	if cmd == nil {
		t.Fatalf("expected async CalcDirSize cmd when inspecting directory")
	}
	msg := cmd()
	next, _ = m.Update(msg)
	m = next.(Model)
	insView := m.View()
	if !strings.Contains(insView, "INSPECTOR") || !strings.Contains(insView, "1 files") {
		t.Errorf("expected INSPECTOR pill and computed folder size in Inspector view")
	}

	// 'Esc' closes Inspector
	next, _ = m.Update(specialKey(tea.KeyEsc))
	m = next.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected viewBrowse after Esc from Inspector")
	}
}

func TestSidebar_FrecencyBookmarksMacOSAndTabs(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	fileA := filepath.Join(dirA, "readme.txt")
	if err := os.WriteFile(fileA, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Frecency ranking & persistence
	frecPath := filepath.Join(t.TempDir(), "frecency.json")
	frec := NewFrecencyStore()
	now := time.Now()
	frec.Record(dirA, now.Add(-48*time.Hour))
	frec.Record(dirB, now.Add(-5*time.Minute))
	frec.Record(dirB, now.Add(-2*time.Minute))
	if err := SaveFrecency(frecPath, frec); err != nil {
		t.Fatalf("SaveFrecency failed: %v", err)
	}
	loadedFrec := LoadFrecency(frecPath)
	top := loadedFrec.TopDirs(5, now, map[string]bool{})
	if len(top) < 2 || top[0].Path != dirB {
		t.Fatalf("expected dirB to rank first by frecency, got %+v", top)
	}

	// Model with injectable macOS hooks + config path
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	m := NewModelWithConfig(dirA, DefaultConfig(), cfgPath, NewStyles(nil))
	var opened, revealed, copiedPath, copiedFile string
	m.openFn = func(p string) error { opened = p; return nil }
	m.revealFn = func(p string) error { revealed = p; return nil }
	m.copyPathFn = func(s string) error { copiedPath = s; return nil }
	m.copyFileFn = func(p string) error { copiedFile = p; return nil }

	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m = next.(Model)

	// macOS bridge actions: O, E, C, W
	next, _ = m.Update(keyMsg('O'))
	m = next.(Model)
	next, _ = m.Update(keyMsg('E'))
	m = next.(Model)
	next, _ = m.Update(keyMsg('C'))
	m = next.(Model)
	next, _ = m.Update(keyMsg('W'))
	m = next.(Model)
	if opened != fileA || revealed != fileA || copiedPath != fileA || copiedFile != fileA {
		t.Fatalf("macOS hooks mismatch: open=%q reveal=%q copyPath=%q copyFile=%q", opened, revealed, copiedPath, copiedFile)
	}

	// Switch to Cursor Mode and bookmark dirA with 'm'
	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)
	next, _ = m.Update(keyMsg('m'))
	m = next.(Model)
	savedCfg, err := LoadConfig(cfgPath)
	if err != nil || len(savedCfg.Bookmarks) != 1 {
		t.Fatalf("expected 1 persisted bookmark after 'm', got err=%v bookmarks=%v", err, savedCfg.Bookmarks)
	}

	// Toggle Favorites sidebar with 'F'
	next, _ = m.Update(keyMsg('F'))
	m = next.(Model)
	if !m.showSidebar || !strings.Contains(m.View(), "PLACES") {
		t.Errorf("expected showSidebar=true and PLACES pill after 'F'")
	}

	// Multi-tab: Ctrl+T opens tab 2, navigate to dirB, '|' enables dual-pane, '{' switches back to tab 1, Ctrl+W closes tab
	next, _ = m.Update(specialKey(tea.KeyCtrlT))
	m = next.(Model)
	if len(m.tabs) != 2 || m.activeTab != 1 {
		t.Fatalf("expected 2 tabs with activeTab=1, got len=%d active=%d", len(m.tabs), m.activeTab)
	}
	m.navigateTo(dirB)

	next, _ = m.Update(keyMsg('|'))
	m = next.(Model)
	if !m.dualPane || !strings.Contains(m.View(), "DUAL") {
		t.Errorf("expected dualPane=true and DUAL pill after '|'")
	}

	next, _ = m.Update(keyMsg('{'))
	m = next.(Model)
	if m.activeTab != 0 || m.currentDir != dirA {
		t.Fatalf("expected '{' to switch back to tab 0 (dirA), got tab=%d dir=%q", m.activeTab, m.currentDir)
	}

	next, _ = m.Update(specialKey(tea.KeyCtrlW))
	m = next.(Model)
	if len(m.tabs) != 1 || m.dualPane {
		t.Fatalf("expected Ctrl+W to close tab and disable dualPane, got tabs=%d dual=%v", len(m.tabs), m.dualPane)
	}
}

func TestCloud_DiscoveryPlaceholdersAndBrctlActions(t *testing.T) {
	fakeHome := t.TempDir()
	icloudDir := filepath.Join(fakeHome, "Library", "Mobile Documents", "com~apple~CloudDocs")
	gdriveDir := filepath.Join(fakeHome, "Library", "CloudStorage", "GoogleDrive-dan@gmail.com")
	onedriveDir := filepath.Join(fakeHome, "Library", "CloudStorage", "OneDrive-Work")
	dropboxDir := filepath.Join(fakeHome, "Dropbox")
	for _, d := range []string{icloudDir, gdriveDir, onedriveDir, dropboxDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	places := DiscoverLocalCloudPlaces(fakeHome)
	if len(places) != 4 {
		t.Fatalf("expected 4 discovered cloud places, got %d: %+v", len(places), places)
	}
	labels := make(map[string]bool)
	for _, pl := range places {
		if pl.Section != "Cloud" {
			t.Errorf("expected section 'Cloud', got %q", pl.Section)
		}
		labels[pl.Label] = true
	}
	for _, want := range []string{"iCloud Drive", "GDrive (dan)", "OneDrive (Work)", "Dropbox"} {
		if !labels[want] {
			t.Errorf("expected cloud label %q in %+v", want, places)
		}
	}

	// .icloud placeholder detection & display even when showHidden=false
	placeholder := filepath.Join(icloudDir, ".Budget.xlsx.icloud")
	if err := os.WriteFile(placeholder, []byte("plist"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadDirEntries(icloudDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].IsCloudOnly || entries[0].Name != "Budget.xlsx" || entries[0].DisplayName() != "Budget.xlsx ☁" {
		t.Fatalf("unexpected .icloud placeholder entry: %+v", entries)
	}

	// Interactive 'D' (download) and 'K' (evict) in Cursor Mode
	m := NewModel(icloudDir, NewStyles(nil))
	var downloaded, evicted string
	m.cloudDownloadFn = func(p string) error { downloaded = p; return nil }
	m.cloudEvictFn = func(p string) error { evicted = p; return nil }
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)
	next, _ = m.Update(keyMsg('D'))
	m = next.(Model)
	next, _ = m.Update(keyMsg('K'))
	m = next.(Model)

	if downloaded != placeholder || evicted != placeholder {
		t.Fatalf("expected brctl hooks on %q, got download=%q evict=%q", placeholder, downloaded, evicted)
	}
}

func TestRcloneFS_RemoteBrowsingAndCrossFSCopy(t *testing.T) {
	// Path helpers
	if !IsRemotePath("gdrive:") || !IsRemotePath("s3:my-bucket/logs") || IsRemotePath("/Users/me") {
		t.Fatalf("IsRemotePath mismatch")
	}
	if got := JoinRemotePath("gdrive:", "docs"); got != "gdrive:docs" {
		t.Fatalf("JoinRemotePath: want gdrive:docs, got %q", got)
	}
	if got := ParentRemotePath("gdrive:docs/2026"); got != "gdrive:docs" {
		t.Fatalf("ParentRemotePath: want gdrive:docs, got %q", got)
	}
	if got := ParentRemotePath("gdrive:docs"); got != "gdrive:" {
		t.Fatalf("ParentRemotePath root: want gdrive:, got %q", got)
	}

	// Mocked RcloneFS
	var copiedArgs []string
	mockRclone := &RcloneFS{
		runner: func(args ...string) ([]byte, error) {
			switch args[0] {
			case "listremotes":
				return []byte("gdrive:\ns3:\n"), nil
			case "lsjson":
				dir := args[len(args)-1]
				if dir == "gdrive:" {
					return []byte(`[{"Path":"docs","Name":"docs","Size":-1,"ModTime":"2026-12-01T10:00:00Z","IsDir":true}]`), nil
				}
				return []byte(`[{"Path":"report.pdf","Name":"report.pdf","Size":2048,"ModTime":"2026-12-02T12:00:00Z","IsDir":false}]`), nil
			case "copyto":
				copiedArgs = append([]string(nil), args...)
				return nil, nil
			}
			return nil, nil
		},
	}

	// Sidebar remote discovery
	remotes := DiscoverRclonePlaces(mockRclone)
	if len(remotes) != 2 || remotes[0].Path != "gdrive:" || remotes[0].Section != "Remotes" {
		t.Fatalf("unexpected rclone sidebar places: %+v", remotes)
	}

	localDir := t.TempDir()
	m := NewModel(localDir, NewStyles(nil))
	m.fs = NewRouterFS(mockRclone)
	m.refreshSidebarPlaces()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Navigate to gdrive: -> enter docs/ -> verify REMOTE pill & entries
	m.navigateTo("gdrive:")
	if m.currentDir != "gdrive:" || len(m.entries) != 1 || !m.entries[0].IsDir {
		t.Fatalf("unexpected gdrive: listing: dir=%q entries=%+v", m.currentDir, m.entries)
	}
	if !strings.Contains(m.View(), "REMOTE") {
		t.Errorf("expected REMOTE pill when browsing rclone remote")
	}

	// Hint 'a' enters gdrive:docs
	next, _ = m.Update(keyMsg('a'))
	m = next.(Model)
	if m.currentDir != "gdrive:docs" || len(m.entries) != 1 || m.entries[0].Name != "report.pdf" {
		t.Fatalf("unexpected gdrive:docs listing: dir=%q entries=%+v", m.currentDir, m.entries)
	}

	// Switch to Cursor Mode, yank remote report.pdf, navigate to localDir, paste -> calls rclone copyto
	next, _ = m.Update(specialKey(tea.KeyTab))
	m = next.(Model)
	next, _ = m.Update(keyMsg('Y'))
	m = next.(Model)
	m.navigateTo(localDir)
	next, _ = m.Update(keyMsg('p'))
	m = next.(Model)
	wantDst := filepath.Join(localDir, "report.pdf")
	if len(copiedArgs) != 3 || copiedArgs[0] != "copyto" || copiedArgs[1] != "gdrive:docs/report.pdf" || copiedArgs[2] != wantDst {
		t.Fatalf("expected rclone copyto gdrive:docs/report.pdf -> %s, got %v", wantDst, copiedArgs)
	}

	// Navigating back to gdrive:docs and quitting safely returns lastLocalDir (localDir)
	m.navigateTo("gdrive:docs")
	next, _ = m.Update(keyMsg('e'))
	m = next.(Model)
	if m.currentDir != "gdrive:" {
		t.Fatalf("expected 'e' from gdrive:docs to return to gdrive:, got %q", m.currentDir)
	}
	if m.ResultPath() != localDir {
		t.Fatalf("expected ResultPath while on remote to fall back to lastLocalDir %q, got %q", localDir, m.ResultPath())
	}
}
