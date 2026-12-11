package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestBuildPaletteCommandsIntegrity(t *testing.T) {
	cmds := BuildPaletteCommands()
	if len(cmds) < 30 {
		t.Fatalf("expected comprehensive command registry, got %d commands", len(cmds))
	}
	seen := make(map[string]bool, len(cmds))
	for _, c := range cmds {
		if c.ID == "" || c.Title == "" || c.Category == "" || c.Shortcut == "" || c.Run == nil {
			t.Fatalf("incomplete palette command: %+v", c)
		}
		if seen[c.ID] {
			t.Fatalf("duplicate command ID: %q", c.ID)
		}
		seen[c.ID] = true
	}
}

func TestFilterPaletteCommands(t *testing.T) {
	all := BuildPaletteCommands()

	// Empty query returns all commands
	if got := FilterPaletteCommands(all, ""); len(got) != len(all) {
		t.Fatalf("expected %d commands for empty query, got %d", len(all), len(got))
	}

	// Match by title
	duMatches := FilterPaletteCommands(all, "disk usage")
	if len(duMatches) == 0 || duMatches[0].ID != "storage.disk_usage" {
		t.Fatalf("expected storage.disk_usage first for 'disk usage', got %+v", duMatches)
	}

	// Match by shortcut (searchable keybinding help)
	clipMatches := FilterPaletteCommands(all, "ctrl+v")
	if len(clipMatches) == 0 || clipMatches[0].ID != "macos.paste_system" {
		t.Fatalf("expected macos.paste_system first for 'ctrl+v', got %+v", clipMatches)
	}

	// Match by category
	trashMatches := FilterPaletteCommands(all, "trash")
	if len(trashMatches) < 3 {
		t.Fatalf("expected multiple trash commands, got %d", len(trashMatches))
	}

	// Non-matching query
	if none := FilterPaletteCommands(all, "zzzz_nonexistent_cmd"); len(none) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(none))
	}
}

func TestCommandPaletteInteractiveFlow(t *testing.T) {
	dir := t.TempDir()
	m := NewModel(dir, NewStyles(nil))
	defer m.closeWatcher()
	m.width = 100
	m.height = 30

	// Open with ':'
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{':'}})
	m = updated.(Model)
	if m.view != viewPalette {
		t.Fatalf("expected viewPalette after ':', got %v", m.view)
	}

	// Close with Esc
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected viewBrowse after Esc, got %v", m.view)
	}

	// Open with Ctrl+K
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	m = updated.(Model)
	if m.view != viewPalette {
		t.Fatalf("expected viewPalette after Ctrl+K, got %v", m.view)
	}

	// Type "hidden" to filter to Toggle Hidden Files
	for _, r := range "hidden" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	view := m.View()
	if !strings.Contains(view, "Command Palette") || !strings.Contains(view, "Toggle Hidden Files") {
		t.Fatalf("expected filtered Command Palette view, got:\n%s", view)
	}

	// Press Enter -> closes palette and toggles m.showHidden
	if m.showHidden {
		t.Fatalf("expected showHidden initially false")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected viewBrowse after executing command, got %v", m.view)
	}
	if !m.showHidden {
		t.Fatalf("expected Toggle Hidden Files command to set showHidden=true")
	}

	// Execute a command that transitions to another view (Disk Usage Cleanup View)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{':'}})
	m = updated.(Model)
	for _, r := range "disk usage" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.view != viewDiskUsage || cmd == nil {
		t.Fatalf("expected Disk Usage command to open viewDiskUsage with async cmd, view=%v cmd=%v", m.view, cmd)
	}
}
