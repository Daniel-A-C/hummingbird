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
	promptConfirmEmptyTrash
	promptConfirmDeletePermanent
	promptRestoreDest
	promptCompress
	promptConflict
	promptFilter
	promptAgent
)

type clipboardMode int

const (
	clipNone clipboardMode = iota
	clipCopy
	clipCut
)

type pasteState struct {
	queue       []string
	mode        clipboardMode
	conflictSrc string
	conflictDst string
	doneCount   int
	skipCount   int
	undoPairs   []BulkRenameOp
}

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
	m.promptTargets = nil
}

func (m *Model) pushUndo(action undoAction) {
	if len(action.pairs) == 0 {
		return
	}
	m.undoStack = append(m.undoStack, action)
	if len(m.undoStack) > 50 {
		m.undoStack = m.undoStack[len(m.undoStack)-50:]
	}
}

func (m *Model) performUndo() {
	if len(m.undoStack) == 0 {
		m.statusMsg = "Nothing to undo"
		return
	}
	last := m.undoStack[len(m.undoStack)-1]
	m.undoStack = m.undoStack[:len(m.undoStack)-1]
	if err := last.apply(); err != nil {
		m.errMsg = fmt.Sprintf("Undo failed: %v", err)
		return
	}
	for _, p := range last.pairs {
		m.removeTrashRecord(p.OldPath)
	}
	m.reloadDir()
	m.refreshSidebarPlaces()
	m.statusMsg = "Undid " + last.description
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

func (m Model) targetEntries() []Entry {
	if len(m.marked) > 0 {
		selected := make([]Entry, 0, len(m.marked))
		for _, e := range m.entries {
			if m.marked[e.Path] {
				selected = append(selected, e)
			}
		}
		if len(selected) > 0 {
			return selected
		}
	}
	if m.cursor >= 0 && m.cursor < len(m.entries) {
		return []Entry{m.entries[m.cursor]}
	}
	return nil
}

func (m *Model) toggleMarkCurrent() {
	if m.cursor < 0 || m.cursor >= len(m.entries) {
		return
	}
	if m.marked == nil {
		m.marked = make(map[string]bool)
	}
	path := m.entries[m.cursor].Path
	if m.marked[path] {
		delete(m.marked, path)
	} else {
		m.marked[path] = true
	}
	if m.cursor < len(m.entries)-1 {
		m.moveCursor(1)
	}
}

func (m *Model) toggleMarkAll() {
	if len(m.entries) == 0 {
		return
	}
	if m.marked == nil {
		m.marked = make(map[string]bool)
	}
	allMarked := true
	for _, e := range m.entries {
		if !m.marked[e.Path] {
			allMarked = false
			break
		}
	}
	if allMarked {
		for _, e := range m.entries {
			delete(m.marked, e.Path)
		}
		m.statusMsg = "Cleared marks"
	} else {
		for _, e := range m.entries {
			m.marked[e.Path] = true
		}
		m.statusMsg = fmt.Sprintf("Marked %d item(s)", len(m.entries))
	}
}

func (m *Model) duplicateTargets() {
	targets := m.targetEntries()
	if len(targets) == 0 {
		if entry, ok := m.activePreviewEntry(); ok {
			targets = []Entry{entry}
		}
	}
	if len(targets) == 0 {
		m.statusMsg = "No item selected to duplicate"
		return
	}

	duplicated := 0
	var lastCreated string
	for _, t := range targets {
		if IsRemotePath(t.Path) {
			ext := ""
			stem := t.Name
			if !t.IsDir {
				ext = filepath.Ext(t.Name)
				stem = strings.TrimSuffix(t.Name, ext)
			}
			dst := JoinRemotePath(m.currentDir, stem+" (copy)"+ext)
			if err := m.activeFS().Copy(t.Path, dst); err != nil {
				m.errMsg = fmt.Sprintf("Duplicate failed for %q: %v", t.Name, err)
				break
			}
			delete(m.marked, t.Path)
			lastCreated = dst
			duplicated++
			continue
		}

		dst, err := DuplicatePath(t.Path)
		if err != nil {
			m.errMsg = fmt.Sprintf("Duplicate failed for %q: %v", t.Name, err)
			break
		}
		delete(m.marked, t.Path)
		lastCreated = dst
		duplicated++
	}

	m.reloadDir()
	if duplicated == 1 && lastCreated != "" && !IsRemotePath(lastCreated) {
		m.selectEntryByPath(lastCreated)
	}
	if m.errMsg == "" && duplicated > 0 {
		if duplicated == 1 {
			m.statusMsg = fmt.Sprintf("Duplicated %q → %q", targets[0].Name, filepath.Base(lastCreated))
		} else {
			m.statusMsg = fmt.Sprintf("Duplicated %d item(s)", duplicated)
		}
	}
}

func (m *Model) yankTargets(mode clipboardMode) {
	targets := m.targetEntries()
	if len(targets) == 0 {
		return
	}
	paths := make([]string, 0, len(targets))
	for _, t := range targets {
		paths = append(paths, t.Path)
	}
	m.clipboardMode = mode
	m.clipboardPaths = paths
	m.marked = make(map[string]bool)

	verb := "Copied"
	if mode == clipCut {
		verb = "Cut"
	}
	m.statusMsg = fmt.Sprintf("%s %d item(s) to clipboard", verb, len(paths))
}

func (m *Model) startPaste() {
	if m.clipboardMode == clipNone || len(m.clipboardPaths) == 0 {
		m.statusMsg = "Clipboard is empty"
		return
	}
	queue := make([]string, len(m.clipboardPaths))
	copy(queue, m.clipboardPaths)
	m.paste = pasteState{
		queue: queue,
		mode:  m.clipboardMode,
	}
	m.continuePaste()
}

func (m *Model) executeSinglePaste(src, dst string, overwrite bool) error {
	if IsRemotePath(src) || IsRemotePath(dst) {
		if m.paste.mode == clipCut {
			if err := m.activeFS().Move(src, dst); err != nil {
				return err
			}
		} else {
			if err := m.activeFS().Copy(src, dst); err != nil {
				return err
			}
		}
		m.paste.doneCount++
		return nil
	}
	if overwrite {
		if filepath.Clean(src) == filepath.Clean(dst) {
			return nil
		}
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	if m.paste.mode == clipCut {
		if err := MovePath(src, dst); err != nil {
			return err
		}
		m.paste.undoPairs = append(m.paste.undoPairs, BulkRenameOp{
			OldPath: dst,
			NewPath: src,
		})
	} else {
		if err := CopyPath(src, dst); err != nil {
			return err
		}
	}
	m.paste.doneCount++
	return nil
}

func (m *Model) continuePaste() {
	for len(m.paste.queue) > 0 {
		src := m.paste.queue[0]
		m.paste.queue = m.paste.queue[1:]

		base := filepath.Base(src)
		if IsRemotePath(src) {
			base = RemoteBaseName(src)
		}
		dst := filepath.Join(m.currentDir, base)
		if IsRemotePath(m.currentDir) {
			dst = JoinRemotePath(m.currentDir, base)
		}

		if m.paste.mode == clipCut && src == dst {
			m.paste.skipCount++
			continue
		}

		if !IsRemotePath(dst) {
			if _, err := os.Lstat(dst); err == nil {
				m.paste.conflictSrc = src
				m.paste.conflictDst = dst
				m.promptKind = promptConflict
				return
			}
		}

		if err := m.executeSinglePaste(src, dst, false); err != nil {
			m.errMsg = fmt.Sprintf("Paste failed: %v", err)
			m.finishPaste(true)
			return
		}
	}
	m.finishPaste(false)
}

func (m *Model) finishPaste(aborted bool) {
	if len(m.paste.undoPairs) > 0 {
		m.pushUndo(undoAction{
			description: fmt.Sprintf("move of %d item(s)", len(m.paste.undoPairs)),
			pairs:       m.paste.undoPairs,
		})
	}
	if m.paste.mode == clipCut && !aborted {
		m.clipboardMode = clipNone
		m.clipboardPaths = nil
	}
	done := m.paste.doneCount
	skipped := m.paste.skipCount
	mode := m.paste.mode
	m.paste = pasteState{}
	m.closePrompt()
	m.reloadDir()

	if m.errMsg != "" {
		return
	}
	verb := "Copied"
	if mode == clipCut {
		verb = "Moved"
	}
	if aborted {
		m.statusMsg = fmt.Sprintf("Paste aborted (%s %d, skipped %d)", strings.ToLower(verb), done, skipped)
	} else if skipped > 0 {
		m.statusMsg = fmt.Sprintf("%s %d item(s) (%d skipped)", verb, done, skipped)
	} else {
		m.statusMsg = fmt.Sprintf("%s %d item(s)", verb, done)
	}
}

func (m Model) updatePrompt(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.promptKind == promptConfirmTrash {
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "Y", "enter":
			targets := m.promptTargets
			if len(targets) == 0 && m.promptTarget.Path != "" {
				targets = []Entry{m.promptTarget}
			}
			m.closePrompt()
			trash := m.trashFn
			if trash == nil {
				trash = MoveToTrashWithRecord
			}
			var undoPairs []BulkRenameOp
			trashedCount := 0
			for _, t := range targets {
				if IsRemotePath(t.Path) {
					if err := m.activeFS().Delete(t.Path, t.IsDir); err != nil {
						m.errMsg = fmt.Sprintf("Remote delete failed for %q: %v", t.Name, err)
						break
					}
					delete(m.marked, t.Path)
					trashedCount++
					continue
				}
				trashedPath, err := trash(t.Path)
				if err != nil {
					m.errMsg = fmt.Sprintf("Trash failed for %q: %v", t.Name, err)
					break
				}
				delete(m.marked, t.Path)
				trashedCount++
				if trashedPath != "" {
					m.recordTrashedItem(trashedPath, t.Path)
					undoPairs = append(undoPairs, BulkRenameOp{
						OldPath: trashedPath,
						NewPath: t.Path,
					})
				}
			}
			if len(undoPairs) > 0 {
				desc := fmt.Sprintf("trash of %d item(s)", len(undoPairs))
				if len(undoPairs) == 1 {
					desc = fmt.Sprintf("trash of %q", filepath.Base(undoPairs[0].NewPath))
				}
				m.pushUndo(undoAction{description: desc, pairs: undoPairs})
			}
			m.reloadDir()
			m.refreshSidebarPlaces()
			if m.errMsg == "" {
				if trashedCount == 1 {
					m.statusMsg = fmt.Sprintf("Moved %q to Trash", targets[0].Name)
				} else {
					m.statusMsg = fmt.Sprintf("Moved %d items to Trash", trashedCount)
				}
			}
			return m, nil
		case "n", "N", "esc", "q":
			m.closePrompt()
			return m, nil
		}
		return m, nil
	}

	if m.promptKind == promptConfirmEmptyTrash {
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "Y":
			m.closePrompt()
			return m.startEmptyTrash()
		case "n", "N", "esc", "q":
			m.closePrompt()
			return m, nil
		}
		return m, nil
	}

	if m.promptKind == promptConfirmDeletePermanent {
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "Y":
			targets := m.promptTargets
			if len(targets) == 0 && m.promptTarget.Path != "" {
				targets = []Entry{m.promptTarget}
			}
			m.closePrompt()
			deletedCount := 0
			for _, t := range targets {
				if err := os.RemoveAll(t.Path); err != nil {
					m.errMsg = fmt.Sprintf("Delete failed for %q: %v", t.Name, err)
					break
				}
				delete(m.marked, t.Path)
				m.removeTrashRecord(t.Path)
				deletedCount++
			}
			m.reloadDir()
			m.refreshSidebarPlaces()
			if m.errMsg == "" {
				if deletedCount == 1 {
					m.statusMsg = fmt.Sprintf("Permanently deleted %q", targets[0].Name)
				} else {
					m.statusMsg = fmt.Sprintf("Permanently deleted %d items", deletedCount)
				}
			}
			return m, nil
		case "n", "N", "esc", "q":
			m.closePrompt()
			return m, nil
		}
		return m, nil
	}

	if m.promptKind == promptConflict {
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "o", "O":
			src, dst := m.paste.conflictSrc, m.paste.conflictDst
			m.promptKind = promptNone
			if err := m.executeSinglePaste(src, dst, true); err != nil {
				m.errMsg = fmt.Sprintf("Overwrite failed: %v", err)
				m.finishPaste(true)
				return m, nil
			}
			m.continuePaste()
			return m, nil
		case "s", "S":
			m.paste.skipCount++
			m.promptKind = promptNone
			m.continuePaste()
			return m, nil
		case "r", "R":
			src := m.paste.conflictSrc
			dst := UniqueDestPath(m.currentDir, filepath.Base(src))
			m.promptKind = promptNone
			if err := m.executeSinglePaste(src, dst, false); err != nil {
				m.errMsg = fmt.Sprintf("Rename paste failed: %v", err)
				m.finishPaste(true)
				return m, nil
			}
			m.continuePaste()
			return m, nil
		case "esc", "q":
			m.finishPaste(true)
			return m, nil
		}
		return m, nil
	}

	switch msg.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		if m.promptKind == promptFilter {
			m.filterQuery = ""
			m.applyFilter()
		}
		m.closePrompt()
		return m, nil
	case tea.KeyEnter:
		if m.promptKind == promptFilter {
			m.closePrompt()
			return m, nil
		}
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
		m.syncLiveFilter()
		return m, nil
	case tea.KeyBackspace:
		if m.promptPos > 0 {
			m.promptText = append(m.promptText[:m.promptPos-1], m.promptText[m.promptPos:]...)
			m.promptPos--
			m.syncLiveFilter()
		}
		return m, nil
	case tea.KeyDelete:
		if m.promptPos < len(m.promptText) {
			m.promptText = append(m.promptText[:m.promptPos], m.promptText[m.promptPos+1:]...)
			m.syncLiveFilter()
		}
		return m, nil
	case tea.KeySpace:
		m.insertPromptRunes([]rune{' '})
		m.syncLiveFilter()
		return m, nil
	case tea.KeyRunes:
		m.insertPromptRunes(msg.Runes)
		m.syncLiveFilter()
		return m, nil
	}
	return m, nil
}

func (m *Model) syncLiveFilter() {
	if m.promptKind == promptFilter {
		m.filterQuery = string(m.promptText)
		m.applyFilter()
	}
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
	targets := m.promptTargets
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
		if IsRemotePath(m.currentDir) {
			target := JoinRemotePath(m.currentDir, strings.TrimSpace(input))
			if err := m.activeFS().Mkdir(target); err != nil {
				m.errMsg = fmt.Sprintf("Create remote folder failed: %v", err)
				return m, nil
			}
			m.reloadDir()
			m.statusMsg = fmt.Sprintf("Created folder %s", strings.TrimSpace(input))
			return m, nil
		}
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
		if renamed != target.Path {
			m.pushUndo(undoAction{
				description: fmt.Sprintf("rename %q -> %q", target.Name, filepath.Base(renamed)),
				pairs:       []BulkRenameOp{{OldPath: renamed, NewPath: target.Path}},
			})
		}
		m.reloadDir()
		m.selectEntryByPath(renamed)
		if renamed != target.Path {
			m.statusMsg = fmt.Sprintf("Renamed to %q", filepath.Base(renamed))
		}
	case promptCompress:
		name := strings.TrimSpace(input)
		if name == "" {
			m.errMsg = "Archive name cannot be empty"
			return m, nil
		}
		if !IsSupportedArchive(name) {
			name += ".zip"
		}
		archivePath := filepath.Join(m.currentDir, name)
		if _, err := os.Lstat(archivePath); err == nil {
			m.errMsg = fmt.Sprintf("%q already exists", name)
			return m, nil
		}
		sources := make([]string, 0, len(targets))
		for _, t := range targets {
			sources = append(sources, t.Path)
		}
		if err := CompressArchive(archivePath, sources); err != nil {
			m.errMsg = fmt.Sprintf("Compress failed: %v", err)
			return m, nil
		}
		m.marked = make(map[string]bool)
		m.reloadDir()
		m.selectEntryByPath(archivePath)
		m.statusMsg = fmt.Sprintf("Created archive %q", name)
	case promptRestoreDest:
		m.restoreToCustomDir(target, input)
	case promptAgent:
		return m.launchInteractiveAgent(input, m.agentPane.conversationID)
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

	reverseOps := make([]BulkRenameOp, len(ops))
	for i, op := range ops {
		reverseOps[i] = BulkRenameOp{OldPath: op.NewPath, NewPath: op.OldPath}
	}
	m.pushUndo(undoAction{
		description: fmt.Sprintf("bulk rename of %d item(s)", len(ops)),
		pairs:       reverseOps,
	})

	m.reloadDir()
	m.statusMsg = fmt.Sprintf("Renamed %d item(s)", len(ops))
	return m, nil
}

func (m Model) renderPromptLine(frameWidth int) string {
	switch m.promptKind {
	case promptConfirmTrash:
		var label string
		if len(m.promptTargets) > 1 {
			label = fmt.Sprintf("Move %d marked items to Trash?  ", len(m.promptTargets))
		} else {
			label = fmt.Sprintf("Move %q to Trash?  ", m.promptTarget.Name)
		}
		hint := m.styles.FooterKey.Render("y)") + " Confirm  •  " + m.styles.FooterKey.Render("n/Esc)") + " Cancel"
		return m.styles.Error.Render(label) + m.styles.Footer.Render(hint)

	case promptConfirmEmptyTrash:
		label := fmt.Sprintf("Permanently empty Trash (%s item(s))?  ", m.promptTarget.Name)
		hint := m.styles.FooterKey.Render("y)") + " Empty Trash  •  " + m.styles.FooterKey.Render("n/Esc)") + " Cancel"
		return m.styles.Error.Render(label) + m.styles.Footer.Render(hint)

	case promptConfirmDeletePermanent:
		var label string
		if len(m.promptTargets) > 1 {
			label = fmt.Sprintf("Permanently delete %d marked items from Trash?  ", len(m.promptTargets))
		} else {
			label = fmt.Sprintf("Permanently delete %q from Trash?  ", m.promptTarget.Name)
		}
		hint := m.styles.FooterKey.Render("y)") + " Delete  •  " + m.styles.FooterKey.Render("n/Esc)") + " Cancel"
		return m.styles.Error.Render(label) + m.styles.Footer.Render(hint)

	case promptConflict:
		name := filepath.Base(m.paste.conflictDst)
		label := fmt.Sprintf("Conflict: %q exists  ", name)
		opts := m.styles.FooterKey.Render("o)") + " Overwrite  •  " +
			m.styles.FooterKey.Render("s)") + " Skip  •  " +
			m.styles.FooterKey.Render("r)") + " Rename  •  " +
			m.styles.FooterKey.Render("Esc)") + " Abort"
		return m.styles.Error.Render(label) + m.styles.Footer.Render(opts)

	case promptNewFile, promptNewDir, promptRename, promptRestoreDest, promptCompress, promptFilter, promptAgent:
		var prefix string
		switch m.promptKind {
		case promptNewFile:
			prefix = "New file: "
		case promptNewDir:
			prefix = "New folder: "
		case promptRename:
			prefix = "Rename: "
		case promptRestoreDest:
			prefix = fmt.Sprintf("Restore %q to: ", truncateToWidth(m.promptTarget.Name, 20))
		case promptCompress:
			prefix = "Archive (.zip/.tar.gz): "
		case promptFilter:
			prefix = "Filter: "
		case promptAgent:
			if len(m.marked) > 0 {
				prefix = fmt.Sprintf("Agent (%d marked): ", len(m.marked))
			} else if m.mode == modeCursor && m.cursor >= 0 && m.cursor < len(m.entries) {
				prefix = fmt.Sprintf("Agent (%s): ", truncateToWidth(m.entries[m.cursor].Name, 18))
			} else {
				prefix = "Agent: "
			}
		}
		before := string(m.promptText[:m.promptPos])
		after := string(m.promptText[m.promptPos:])
		cursor := m.styles.CursorMarker.Render("▏")
		if m.promptKind == promptAgent && len(m.promptText) == 0 {
			placeholder := "ask Antigravity (or Enter for interactive session)"
			avail := frameWidth - len(prefix) - 2
			if avail > 8 {
				placeholder = truncateToWidth(placeholder, avail)
				return m.styles.KeyBadge.Render(prefix) + cursor + m.styles.Muted.Render(placeholder)
			}
		}
		return m.styles.KeyBadge.Render(prefix) + m.styles.File.Render(before) + cursor + m.styles.File.Render(after)
	}
	return ""
}
