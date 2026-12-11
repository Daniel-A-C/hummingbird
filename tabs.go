package main

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// TabState holds the independent navigation state for a single tab / pane.
type TabState struct {
	currentDir  string
	allEntries  []Entry
	entries     []Entry
	filterQuery string
	gitStatus   map[string]string
	history     []string
	historyIdx  int
	prevDir     string
	page        int
	cursor      int
}

func (m *Model) snapshotActiveTab() TabState {
	return TabState{
		currentDir:  m.currentDir,
		allEntries:  m.allEntries,
		entries:     m.entries,
		filterQuery: m.filterQuery,
		gitStatus:   m.gitStatus,
		history:     m.history,
		historyIdx:  m.historyIdx,
		prevDir:     m.prevDir,
		page:        m.page,
		cursor:      m.cursor,
	}
}

func (m *Model) restoreTab(tab TabState) {
	m.currentDir = tab.currentDir
	m.allEntries = tab.allEntries
	m.entries = tab.entries
	m.filterQuery = tab.filterQuery
	m.gitStatus = tab.gitStatus
	m.history = tab.history
	m.historyIdx = tab.historyIdx
	m.prevDir = tab.prevDir
	m.page = tab.page
	m.cursor = tab.cursor
	m.clampPagination()
	m.syncWatcher()
}

func (m *Model) syncActiveTab() {
	if len(m.tabs) == 0 {
		m.tabs = []TabState{m.snapshotActiveTab()}
		m.activeTab = 0
		return
	}
	m.tabs[m.activeTab] = m.snapshotActiveTab()
}

func (m *Model) newTab() {
	m.syncActiveTab()
	clone := TabState{
		currentDir: m.currentDir,
		history:    []string{m.currentDir},
		historyIdx: 0,
	}
	m.tabs = append(m.tabs, clone)
	m.activeTab = len(m.tabs) - 1
	m.restoreTab(clone)
	m.reloadDir()
	m.syncActiveTab()
	m.statusMsg = fmt.Sprintf("Opened tab %d", m.activeTab+1)
}

func (m *Model) closeActiveTab() {
	if len(m.tabs) <= 1 {
		m.statusMsg = "Cannot close the last tab"
		return
	}
	m.tabs = append(m.tabs[:m.activeTab], m.tabs[m.activeTab+1:]...)
	if m.activeTab >= len(m.tabs) {
		m.activeTab = len(m.tabs) - 1
	}
	m.restoreTab(m.tabs[m.activeTab])
	if len(m.tabs) < 2 {
		m.dualPane = false
	}
	m.statusMsg = fmt.Sprintf("Switched to tab %d/%d", m.activeTab+1, len(m.tabs))
}

func (m *Model) switchTab(delta int) {
	if len(m.tabs) <= 1 {
		return
	}
	m.syncActiveTab()
	m.activeTab = (m.activeTab + delta + len(m.tabs)) % len(m.tabs)
	m.restoreTab(m.tabs[m.activeTab])
	m.reloadDir()
	m.syncActiveTab()
}

func (m *Model) toggleDualPane() {
	if !m.dualPane {
		if len(m.tabs) < 2 {
			m.syncActiveTab()
			clone := TabState{
				currentDir: m.currentDir,
				allEntries: append([]Entry(nil), m.allEntries...),
				entries:    append([]Entry(nil), m.entries...),
				gitStatus:  m.gitStatus,
				history:    []string{m.currentDir},
			}
			m.tabs = append(m.tabs, clone)
		}
		m.dualPane = true
		m.statusMsg = "Dual-pane enabled ({ / } to switch panes)"
	} else {
		m.dualPane = false
		m.statusMsg = "Dual-pane disabled"
	}
}

func (m *Model) toggleBookmarkCurrentDir() {
	clean := filepath.Clean(m.currentDir)
	short := shortenHomePath(clean)
	for i, bm := range m.config.Bookmarks {
		if filepath.Clean(expandHomePath(bm)) == clean {
			m.config.Bookmarks = append(m.config.Bookmarks[:i], m.config.Bookmarks[i+1:]...)
			m.saveConfig()
			m.refreshSidebarPlaces()
			m.statusMsg = fmt.Sprintf("Removed bookmark %q", filepath.Base(clean))
			return
		}
	}
	m.config.Bookmarks = append(m.config.Bookmarks, short)
	m.saveConfig()
	m.refreshSidebarPlaces()
	m.statusMsg = fmt.Sprintf("Bookmarked %q", filepath.Base(clean))
}

func (m *Model) refreshSidebarPlaces() {
	places := BuildSidebarPlacesWithTrash(m.config.Bookmarks, m.frecency, m.activeTrashDir())
	if m.fs != nil && m.fs.Remote != nil {
		places = append(places, DiscoverRclonePlaces(m.fs.Remote)...)
	}
	m.sidebarPlaces = places
	if m.sidebarCursor >= len(m.sidebarPlaces) {
		m.sidebarCursor = 0
	}
}

func (m Model) updateSidebar(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "ctrl+b", "tab":
		m.sidebarFocused = false
		return m, nil
	case "up", "k":
		if len(m.sidebarPlaces) > 0 {
			if m.sidebarCursor > 0 {
				m.sidebarCursor--
			} else {
				m.sidebarCursor = len(m.sidebarPlaces) - 1
			}
		}
		return m, nil
	case "down", "j":
		if len(m.sidebarPlaces) > 0 {
			m.sidebarCursor = (m.sidebarCursor + 1) % len(m.sidebarPlaces)
		}
		return m, nil
	case "enter", "l", "right":
		if m.sidebarCursor >= 0 && m.sidebarCursor < len(m.sidebarPlaces) {
			m.navigateTo(m.sidebarPlaces[m.sidebarCursor].Path)
			m.sidebarFocused = false
		}
		return m, nil
	case "e", "E", "backspace", "delete":
		if m.sidebarCursor >= 0 && m.sidebarCursor < len(m.sidebarPlaces) {
			pl := m.sidebarPlaces[m.sidebarCursor]
			if m.isTrashPlace(pl) {
				m.openEmptyTrashPrompt()
				return m, nil
			}
			if pl.Section == "Volumes" {
				return m.startEjectVolume(pl.Path)
			}
			if _, ok := VolumeRootForPath(pl.Path); ok {
				return m.startEjectVolume(pl.Path)
			}
			m.statusMsg = fmt.Sprintf("%q is not an ejectable volume", pl.Label)
		}
		return m, nil
	}

	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		idx := int(key[0] - '1')
		if idx < len(m.sidebarPlaces) {
			m.navigateTo(m.sidebarPlaces[idx].Path)
			m.sidebarFocused = false
		}
	}
	return m, nil
}

func (m Model) renderTabBar(frameWidth int) string {
	if len(m.tabs) <= 1 {
		return ""
	}
	m.syncActiveTab()
	parts := make([]string, 0, len(m.tabs))
	for i, tab := range m.tabs {
		var name string
		if IsRemotePath(tab.currentDir) {
			name = RemoteBaseName(tab.currentDir)
		} else {
			name = filepath.Base(tab.currentDir)
		}
		if name == "" || name == "." {
			name = tab.currentDir
		}
		label := fmt.Sprintf("%d:%s", i+1, truncateToWidth(name, 14))
		if i == m.activeTab {
			parts = append(parts, m.styles.ModePill.Render(label))
		} else {
			parts = append(parts, m.styles.OffPill.Render(label))
		}
	}
	return truncateToWidth(strings.Join(parts, " "), frameWidth)
}

func (m Model) renderSidebarPane(width, height int) string {
	r := m.styles.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}

	innerW := width - 2
	if innerW < 10 {
		innerW = 10
	}

	var rows []string
	lastSection := ""
	for i, pl := range m.sidebarPlaces {
		if pl.Section != lastSection {
			if lastSection != "" {
				rows = append(rows, "")
			}
			rows = append(rows, m.styles.Muted.Render(strings.ToUpper(pl.Section)))
			lastSection = pl.Section
		}
		isFocusedSel := m.sidebarFocused && i == m.sidebarCursor
		isCurrent := filepath.Clean(pl.Path) == filepath.Clean(m.currentDir)

		num := "  "
		if i < 9 {
			num = m.styles.Muted.Render(fmt.Sprintf("%d ", i+1))
		}
		lead := " "
		if isFocusedSel {
			lead = m.styles.CursorMarker.Render("▸")
		}
		labelMax := innerW - 4
		suffix := ""
		if pl.Section == "Volumes" {
			labelMax = innerW - 6
			suffix = " " + m.styles.Muted.Render("⏏")
		} else if m.isTrashPlace(pl) {
			if count := TrashItemCount(pl.Path); count > 0 {
				badge := fmt.Sprintf("(%d)", count)
				labelMax = innerW - 5 - len(badge)
				suffix = " " + m.styles.Muted.Render(badge)
			}
		}
		if labelMax < 4 {
			labelMax = 4
		}
		label := truncateToWidth(pl.Label, labelMax)
		var styledLabel string
		switch {
		case isCurrent:
			styledLabel = m.styles.AppTitle.Render(label)
		default:
			styledLabel = m.styles.File.Render(label)
		}
		row := lead + num + styledLabel + suffix
		if isFocusedSel {
			row = m.styles.CursorRow.Width(innerW).Render(row)
		}
		rows = append(rows, row)
		if len(rows) >= height {
			break
		}
	}

	borderColor := lipgloss.Color("#44475A")
	if m.sidebarFocused {
		borderColor = lipgloss.Color("#4EC9B0")
	}

	return r.NewStyle().
		Width(width).
		Height(height).
		Border(lipgloss.NormalBorder(), false, true, false, false).
		BorderForeground(borderColor).
		Render(strings.Join(rows, "\n"))
}

func (m Model) renderDualPaneBody(totalWidth int) string {
	if len(m.tabs) < 2 || totalWidth < 72 {
		return m.renderEntries(totalWidth)
	}

	r := m.styles.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	paneHeight := m.maxEntryLines()
	if paneHeight > 23 {
		paneHeight = 23
	}
	if paneHeight < 8 {
		paneHeight = 8
	}

	gap := 2
	leftW := (totalWidth - gap) / 2
	rightW := totalWidth - leftW - gap

	otherIdx := (m.activeTab + 1) % len(m.tabs)
	otherTab := m.tabs[otherIdx]

	activeTitle := m.styles.AppTitle.Render(fmt.Sprintf("Tab %d · %s", m.activeTab+1, truncatePathLeft(shortenHomePath(m.currentDir), leftW-12)))
	activeBody := activeTitle + "\n" + m.renderEntries(leftW-4)
	activeBox := m.styles.LocationBox.Width(leftW - 2).Height(paneHeight).Render(activeBody)

	// Render inactive pane's listing cleanly
	otherTitle := m.styles.Muted.Render(fmt.Sprintf("Tab %d · %s", otherIdx+1, truncatePathLeft(shortenHomePath(otherTab.currentDir), rightW-12)))
	otherRows := []string{otherTitle}
	maxItems := paneHeight - 3
	if maxItems < 3 {
		maxItems = 3
	}
	if len(otherTab.entries) == 0 {
		otherRows = append(otherRows, "  "+m.styles.Empty.Render("(empty)"))
	} else {
		for i, e := range otherTab.entries {
			if i >= maxItems {
				otherRows = append(otherRows, m.styles.Muted.Render(fmt.Sprintf("  … +%d more", len(otherTab.entries)-i)))
				break
			}
			name := truncateToWidth(e.DisplayName(), rightW-6)
			otherRows = append(otherRows, "  "+m.styleEntry(e, name))
		}
	}
	otherBox := m.styles.PreviewBox.Width(rightW - 2).Height(paneHeight).Render(strings.Join(otherRows, "\n"))

	return lipgloss.JoinHorizontal(lipgloss.Top, activeBox, strings.Repeat(" ", gap), otherBox)
}
