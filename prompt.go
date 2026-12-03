package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type promptKind int

const (
	promptNone promptKind = iota
	promptNewFile
	promptNewDir
	promptRename
	promptConfirmTrash
)

type bulkRenameDoneMsg struct {
	tmpPath string
	dir     string
	entries []Entry
	err     error
}

func (m *Model) openPrompt(kind promptKind, initial string, cursorPos int, target Entry) {
	m.promptKind = kind
	m.promptText = []rune(initial)
	if cursorPos < 0 {
		cursorPos = 0
	}
	if cursorPos > len(m.promptText) {
		cursorPos = len(m.promptText)
	}
	m.promptPos = cursorPos
	m.promptTarget = target
	m.errMsg = ""
	m.statusMsg = ""
}

func (m *Model) closePrompt() {
	m.promptKind = promptNone
	m.promptText = nil
	m.promptPos = 0
	m.promptTarget = Entry{}
}

func (m *Model) selectEntryByPath(targetPath string) {
	cleanTarget := filepath.Clean(targetPath)
	for i, e := range m.entries {
		if filepath.Clean(e.Path) == cleanTarget {
			m.cursor = i
			m.page = i / m.pageSize()
			return
		}
	}
}

func (m Model) updatePrompt(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.promptKind == promptConfirmTrash {
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "Y", "enter":
			target := m.promptTarget
			m.closePrompt()
			trash := m.trashFn
			if trash == nil {
				trash = MoveToTrash
			}
			if err := trash(target.Path); err != nil {
				m.errMsg = fmt.Sprintf("Trash failed: %v", err)
			} else {
				m.reloadDir()
				m.statusMsg = fmt.Sprintf("Moved %q to Trash", target.Name)
			}
			return m, nil
		case "n", "N", "esc", "q":
			m.closePrompt()
			return m, nil
		}
		return m, nil
	}

	switch msg.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		m.closePrompt()
		return m, nil
	case tea.KeyEnter:
		return m.submitTextPrompt()
	case tea.KeyLeft:
		if m.promptPos > 0 {
			m.promptPos--
		}
		return m, nil
	case tea.KeyRight:
		if m.promptPos < len(m.promptText) {
			m.promptPos++
		}
		return m, nil
	case tea.KeyHome, tea.KeyCtrlA:
		m.promptPos = 0
		return m, nil
	case tea.KeyEnd, tea.KeyCtrlE:
		m.promptPos = len(m.promptText)
		return m, nil
	case tea.KeyCtrlU:
		m.promptText = m.promptText[m.promptPos:]
		m.promptPos = 0
		return m, nil
	case tea.KeyBackspace:
		if m.promptPos > 0 {
			m.promptText = append(m.promptText[:m.promptPos-1], m.promptText[m.promptPos:]...)
			m.promptPos--
		}
		return m, nil
	case tea.KeyDelete:
		if m.promptPos < len(m.promptText) {
			m.promptText = append(m.promptText[:m.promptPos], m.promptText[m.promptPos+1:]...)
		}
		return m, nil
	case tea.KeySpace:
		m.insertPromptRunes([]rune{' '})
		return m, nil
	case tea.KeyRunes:
		m.insertPromptRunes(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m *Model) insertPromptRunes(rs []rune) {
	if len(rs) == 0 {
		return
	}
	updated := make([]rune, 0, len(m.promptText)+len(rs))
	updated = append(updated, m.promptText[:m.promptPos]...)
	updated = append(updated, rs...)
	updated = append(updated, m.promptText[m.promptPos:]...)
	m.promptText = updated
	m.promptPos += len(rs)
}

func (m Model) submitTextPrompt() (tea.Model, tea.Cmd) {
	input := string(m.promptText)
	kind := m.promptKind
	target := m.promptTarget
	m.closePrompt()

	switch kind {
	case promptNewFile:
		created, err := CreatePath(m.currentDir, input, false)
		if err != nil {
			m.errMsg = fmt.Sprintf("Create failed: %v", err)
			return m, nil
		}
		m.reloadDir()
		m.selectEntryByPath(created)
		m.statusMsg = fmt.Sprintf("Created %s", strings.TrimSpace(input))
	case promptNewDir:
		created, err := CreatePath(m.currentDir, input, true)
		if err != nil {
			m.errMsg = fmt.Sprintf("Create folder failed: %v", err)
			return m, nil
		}
		m.reloadDir()
		m.selectEntryByPath(created)
		m.statusMsg = fmt.Sprintf("Created folder %s", strings.TrimSpace(input))
	case promptRename:
		renamed, err := RenamePath(target.Path, input)
		if err != nil {
			m.errMsg = fmt.Sprintf("Rename failed: %v", err)
			return m, nil
		}
		m.reloadDir()
		m.selectEntryByPath(renamed)
		if renamed != target.Path {
			m.statusMsg = fmt.Sprintf("Renamed to %q", filepath.Base(renamed))
		}
	}
	return m, nil
}

func (m Model) startBulkRename() (tea.Model, tea.Cmd) {
	if len(m.entries) == 0 {
		m.errMsg = "No entries to bulk rename"
		return m, nil
	}
	editor := ResolveEditor(m.config.Editor)
	if editor == "" {
		m.errMsg = "No editor found (set $EDITOR or config editor)"
		return m, nil
	}

	tmp, err := os.CreateTemp("", "hummingbird-rename-*.txt")
	if err != nil {
		m.errMsg = fmt.Sprintf("Bulk rename failed: %v", err)
		return m, nil
	}
	tmpPath := tmp.Name()

	var b strings.Builder
	snapshot := make([]Entry, len(m.entries))
	copy(snapshot, m.entries)
	for _, e := range snapshot {
		b.WriteString(e.Name)
		b.WriteByte('\n')
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		m.errMsg = fmt.Sprintf("Bulk rename failed: %v", err)
		return m, nil
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		m.errMsg = fmt.Sprintf("Bulk rename failed: %v", err)
		return m, nil
	}

	dir := m.currentDir
	cmd := exec.Command(editor, tmpPath)
	return m, tea.ExecProcess(cmd, func(execErr error) tea.Msg {
		return bulkRenameDoneMsg{
			tmpPath: tmpPath,
			dir:     dir,
			entries: snapshot,
			err:     execErr,
		}
	})
}

func (m Model) handleBulkRenameDone(msg bulkRenameDoneMsg) (tea.Model, tea.Cmd) {
	defer func() { _ = os.Remove(msg.tmpPath) }()

	if msg.err != nil {
		m.errMsg = fmt.Sprintf("Editor exited with error: %v", msg.err)
		return m, nil
	}

	data, err := os.ReadFile(msg.tmpPath)
	if err != nil {
		m.errMsg = fmt.Sprintf("Failed to read edited names: %v", err)
		return m, nil
	}

	raw := strings.TrimRight(string(data), "\r\n")
	var newNames []string
	if raw != "" {
		newNames = strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	}

	ops, err := PlanBulkRenames(msg.dir, msg.entries, newNames)
	if err != nil {
		m.errMsg = fmt.Sprintf("Bulk rename aborted: %v", err)
		return m, nil
	}
	if len(ops) == 0 {
		m.statusMsg = "Bulk rename: no changes"
		return m, nil
	}

	if err := ApplyBulkRenames(ops); err != nil {
		m.errMsg = fmt.Sprintf("Bulk rename failed: %v", err)
		m.reloadDir()
		return m, nil
	}

	m.reloadDir()
	m.statusMsg = fmt.Sprintf("Renamed %d item(s)", len(ops))
	return m, nil
}

func (m Model) renderPromptLine(frameWidth int) string {
	switch m.promptKind {
	case promptConfirmTrash:
		label := fmt.Sprintf("Move %q to Trash?  ", m.promptTarget.Name)
		hint := m.styles.FooterKey.Render("y)") + " Confirm  •  " + m.styles.FooterKey.Render("n/Esc)") + " Cancel"
		return m.styles.Error.Render(label) + m.styles.Footer.Render(hint)

	case promptNewFile, promptNewDir, promptRename:
		var prefix string
		switch m.promptKind {
		case promptNewFile:
			prefix = "New file: "
		case promptNewDir:
			prefix = "New folder: "
		case promptRename:
			prefix = "Rename: "
		}
		before := string(m.promptText[:m.promptPos])
		after := string(m.promptText[m.promptPos:])
		cursor := m.styles.CursorMarker.Render("▏")
		return m.styles.KeyBadge.Render(prefix) + m.styles.File.Render(before) + cursor + m.styles.File.Render(after)
	}
	return ""
}
