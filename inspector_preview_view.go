package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type dirSizeMsg struct {
	path      string
	bytes     int64
	fileCount int
}

type inspectorState struct {
	entry       Entry
	perm        string
	symlinkDest string
	tags        []string
	gitBadge    string
	dirBytes    int64
	dirFiles    int
	dirLoading  bool
}

func (m *Model) activePreviewEntry() (Entry, bool) {
	if len(m.entries) == 0 {
		return Entry{}, false
	}
	idx := m.cursor
	if m.mode == modeHint {
		start, end := m.pageBounds()
		if idx < start || idx >= end {
			idx = start
		}
	}
	if idx < 0 || idx >= len(m.entries) {
		idx = 0
	}
	return m.entries[idx], true
}

func (m *Model) openInspector() tea.Cmd {
	entry, ok := m.activePreviewEntry()
	if !ok {
		// Inspect current directory if empty.
		info, err := os.Stat(m.currentDir)
		if err != nil {
			m.errMsg = fmt.Sprintf("Cannot inspect: %v", err)
			return nil
		}
		entry = Entry{
			Name:    filepath.Base(m.currentDir),
			Path:    m.currentDir,
			IsDir:   true,
			ModTime: info.ModTime(),
		}
	}

	perm := "--"
	if info, err := os.Lstat(entry.Path); err == nil {
		perm = fmt.Sprintf("%s (%04o)", info.Mode().String(), info.Mode().Perm())
	}
	symDest := ""
	if entry.IsSymlink {
		symDest, _ = os.Readlink(entry.Path)
	}

	m.inspector = inspectorState{
		entry:       entry,
		perm:        perm,
		symlinkDest: symDest,
		tags:        ReadMacOSTags(entry.Path),
		gitBadge:    m.gitStatus[entry.Name],
		dirLoading:  entry.IsDir && !entry.IsBrokenSymlink,
	}
	m.view = viewInspector

	if m.inspector.dirLoading {
		targetPath := entry.Path
		return func() tea.Msg {
			b, count := CalcDirSize(targetPath)
			return dirSizeMsg{path: targetPath, bytes: b, fileCount: count}
		}
	}
	return nil
}

func (m Model) handleDirSizeMsg(msg dirSizeMsg) (tea.Model, tea.Cmd) {
	if m.view == viewInspector && m.inspector.entry.Path == msg.path {
		m.inspector.dirBytes = msg.bytes
		m.inspector.dirFiles = msg.fileCount
		m.inspector.dirLoading = false
	}
	return m, nil
}

func (m Model) updateInspector(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "q", "I":
		m.view = viewBrowse
		return m, nil
	case "w":
		m.triggerQuickLook(m.inspector.entry.Path)
		return m, nil
	case "A", "ctrl+o":
		return m, m.openOpenWithPicker([]Entry{m.inspector.entry})
	}
	return m, nil
}

func (m Model) renderInspectorView() string {
	fw := m.frameWidth()
	ins := m.inspector
	e := ins.entry

	header := renderSplitLine(
		m.styles.AppTitle.Render("hummingbird")+m.styles.Muted.Render("  ·  Get Info"),
		m.styles.ModePill.Render("INSPECTOR"),
		fw,
	)

	boxInnerWidth := fw - 2
	if boxInnerWidth < 20 {
		boxInnerWidth = 20
	}
	contentWidth := boxInnerWidth - 4
	if contentWidth < 12 {
		contentWidth = 12
	}

	kind := "File"
	switch {
	case e.IsBrokenSymlink:
		kind = "Broken Symlink"
	case e.IsDir && e.IsSymlink:
		kind = "Symlink → Directory"
	case e.IsDir:
		kind = "Directory"
	case e.IsSymlink:
		kind = "Symlink"
	case e.IsExecutable:
		kind = "Executable"
	case e.Ext != "":
		kind = strings.ToUpper(e.Ext) + " File"
	}

	var sizeStr string
	if e.IsDir {
		if ins.dirLoading {
			sizeStr = "Calculating…"
		} else {
			sizeStr = fmt.Sprintf("%s (%d files)", FormatSize(ins.dirBytes, false), ins.dirFiles)
		}
	} else {
		sizeStr = fmt.Sprintf("%s (%d bytes)", FormatSize(e.Size, false), e.Size)
	}

	modStr := "--"
	if !e.ModTime.IsZero() {
		modStr = fmt.Sprintf("%s (%s ago)", e.ModTime.Format("2006-01-02 15:04"), FormatRelativeTime(e.ModTime, time.Now()))
	}

	kv := func(label, val string) string {
		lbl := m.styles.Muted.Render(fmt.Sprintf("%-13s", label+":"))
		avail := contentWidth - 14
		if avail < 10 {
			avail = 10
		}
		return lbl + " " + m.styles.File.Render(truncateToWidth(val, avail))
	}

	rows := []string{
		kv("Name", e.DisplayName()),
		kv("Kind", kind),
		kv("Path", truncatePathLeft(shortenHomePath(e.Path), contentWidth-14)),
		kv("Size", sizeStr),
		kv("Modified", modStr),
		kv("Permissions", ins.perm),
	}
	if ins.symlinkDest != "" {
		rows = append(rows, kv("Target", ins.symlinkDest))
	}
	if ins.gitBadge != "" {
		rows = append(rows, kv("Git Status", ins.gitBadge))
	}
	if len(ins.tags) > 0 {
		rows = append(rows, kv("Finder Tags", strings.Join(ins.tags, ", ")))
	}

	card := m.styles.CardBox.Width(boxInnerWidth).Render(strings.Join(rows, "\n"))
	divider := renderDivider(m.styles.Divider, fw)
	footer := m.styles.Footer.Render(
		m.styles.FooterKey.Render("w)") + " Quick Look  •  " +
			m.styles.FooterKey.Render("Esc / q / I)") + " Back",
	)

	assembled := lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		"",
		card,
		"",
		divider,
		footer,
	)
	return renderFrame(m.styles.Renderer, fw, assembled)
}

func (m *Model) triggerQuickLook(path string) {
	if path == "" {
		return
	}
	ql := m.quickLookFn
	if ql == nil {
		ql = LaunchQuickLook
	}
	if err := ql(path); err != nil {
		m.errMsg = err.Error()
		return
	}
	m.statusMsg = fmt.Sprintf("Opened Quick Look for %q", filepath.Base(path))
}

// renderMillerBody renders the 3-pane Miller Columns (Parent | Current | Preview)
// or 2-pane (Current | Preview) layout when Preview Pane is enabled.
func (m Model) renderMillerBody(totalWidth int) string {
	paneHeight := m.maxEntryLines()
	if paneHeight > 23 {
		paneHeight = 23
	}
	if paneHeight < 8 {
		paneHeight = 8
	}

	// Wide terminals (>= 96 cols): 3-pane Parent | Current | Preview.
	// Medium terminals (>= 68 cols): 2-pane Current | Preview.
	// Narrow terminals (< 68 cols): fall back cleanly to single Current column.
	if totalWidth < 68 {
		return m.renderEntries(totalWidth)
	}

	r := m.styles.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}

	showParent := totalWidth >= 96
	gap := 2

	var parentW, currentW, previewW int
	if showParent {
		parentW = totalWidth * 20 / 100
		if parentW < 16 {
			parentW = 16
		}
		previewW = totalWidth * 38 / 100
		if previewW < 26 {
			previewW = 26
		}
		currentW = totalWidth - parentW - previewW - (gap * 2)
	} else {
		previewW = totalWidth * 44 / 100
		currentW = totalWidth - previewW - gap
	}

	currentPane := r.NewStyle().Width(currentW).Height(paneHeight).Render(m.renderEntries(currentW))
	previewPane := m.renderPreviewPane(previewW, paneHeight)

	if !showParent {
		return lipgloss.JoinHorizontal(lipgloss.Top, currentPane, strings.Repeat(" ", gap), previewPane)
	}

	parentPane := m.renderParentPane(parentW, paneHeight)
	return lipgloss.JoinHorizontal(
		lipgloss.Top,
		parentPane,
		strings.Repeat(" ", gap),
		currentPane,
		strings.Repeat(" ", gap),
		previewPane,
	)
}

func (m Model) renderParentPane(width, height int) string {
	r := m.styles.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}

	parent := ParentDir(m.currentDir)
	if parent == m.currentDir {
		return r.NewStyle().Width(width).Height(height).Render(m.styles.Muted.Render("/"))
	}

	entries, err := ReadDirEntries(parent, m.showHidden)
	if err != nil {
		return r.NewStyle().Width(width).Height(height).Render(m.styles.Muted.Render("…"))
	}
	SortEntries(entries, m.sortField, m.sortDesc, m.foldersFirst)

	curBase := filepath.Base(m.currentDir)
	activeIdx := 0
	for i, e := range entries {
		if e.Name == curBase {
			activeIdx = i
			break
		}
	}

	start := 0
	if activeIdx >= height {
		start = activeIdx - height + 1
	}
	end := start + height
	if end > len(entries) {
		end = len(entries)
	}

	innerW := width - 2
	if innerW < 8 {
		innerW = 8
	}
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		e := entries[i]
		name := truncateToWidth(e.DisplayName(), innerW)
		if e.Name == curBase {
			rows = append(rows, m.styles.CursorRow.Width(width).Render(m.styles.AppTitle.Render("▸ "+name)))
		} else {
			rows = append(rows, m.styles.Muted.Render("  "+name))
		}
	}

	return r.NewStyle().
		Width(width).
		Height(height).
		Border(lipgloss.NormalBorder(), false, true, false, false).
		BorderForeground(lipgloss.Color("#44475A")).
		Render(strings.Join(rows, "\n"))
}

func (m Model) renderPreviewPane(width, height int) string {
	innerW := width - 4 // border (2) + horizontal padding (2)
	if innerW < 12 {
		innerW = 12
	}
	innerH := height - 2 // top/bottom border
	if innerH < 4 {
		innerH = 4
	}

	entry, ok := m.activePreviewEntry()
	var body string
	if !ok {
		body = m.styles.Empty.Render("(nothing to preview)")
	} else {
		pv := GeneratePreview(entry, innerH-2, innerW)
		titleLine := m.styles.AppTitle.Render(truncateToWidth(pv.Title, innerW))
		kindText := pv.Kind
		var contentLines []string

		if IsThumbnailCandidate(entry) {
			proto := m.activeImageProtocol()
			thumbRows := innerH - 6
			if thumbRows < 4 {
				thumbRows = 4
			}
			key := thumbCacheKey(entry, proto, innerW, thumbRows)
			if proto != imgProtoNone && m.previewThumb.cache != nil {
				if cached, found := m.previewThumb.cache[key]; found && len(cached.lines) > 0 {
					kindText = fmt.Sprintf("%s · %s", pv.Kind, cached.proto.Label())
					contentLines = append(contentLines, cached.lines...)
					metaLine := fmt.Sprintf("%s  ·  w: Quick Look", FormatSize(entry.Size, false))
					contentLines = append(contentLines, "", m.styles.Muted.Render(truncateToWidth(metaLine, innerW)))
				}
			}
			if len(contentLines) == 0 {
				contentLines = append(contentLines, pv.Lines...)
				if proto != imgProtoNone && m.previewThumb.pendingKey == key {
					contentLines = append(contentLines, "", m.styles.Muted.Render("Rendering thumbnail…"))
				}
			}
		} else {
			contentLines = pv.Lines
		}

		kindLine := m.styles.Muted.Render(truncateToWidth(kindText, innerW))
		lines := []string{titleLine, kindLine, ""}
		lines = append(lines, contentLines...)
		if len(lines) > innerH {
			lines = lines[:innerH]
		}
		body = strings.Join(lines, "\n")
	}

	return m.styles.PreviewBox.Width(width - 2).Height(innerH).Render(body)
}
