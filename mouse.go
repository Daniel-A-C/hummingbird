package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const doubleClickWindow = 400 * time.Millisecond

type mouseClickState struct {
	lastTime time.Time
	lastIdx  int
	lastDir  string
}

// BreadcrumbSegment maps a visual column span in the location card to its directory path.
type BreadcrumbSegment struct {
	Label  string
	Path   string
	StartX int
	EndX   int
}

// BuildBreadcrumbSegments computes clickable horizontal spans (relative to breadcrumb text start)
// for each path segment in rawPath (e.g. "~/Documents/programs/hummingbird").
func BuildBreadcrumbSegments(fullDir string, maxWidth int) []BreadcrumbSegment {
	if fullDir == "" || IsRemotePath(fullDir) {
		return nil
	}
	cleanDir := filepath.Clean(fullDir)
	rawPath := shortenHomePath(cleanDir)
	displayPath := truncatePathLeft(rawPath, maxWidth)

	home, _ := os.UserHomeDir()
	home = filepath.Clean(home)

	// Build full segment chain from rawPath so we can map displayed segments back to real paths.
	parts := strings.Split(rawPath, "/")
	var fullSegs []BreadcrumbSegment
	var acc string
	for i, part := range parts {
		if i == 0 && part == "" {
			// Root "/"
			acc = "/"
			fullSegs = append(fullSegs, BreadcrumbSegment{Label: "/", Path: "/"})
			continue
		}
		if i == 0 && part == "~" && home != "" {
			acc = home
			fullSegs = append(fullSegs, BreadcrumbSegment{Label: "~", Path: home})
			continue
		}
		if part == "" {
			continue
		}
		if acc == "" || acc == "/" {
			acc = "/" + part
		} else {
			acc = filepath.Join(acc, part)
		}
		fullSegs = append(fullSegs, BreadcrumbSegment{Label: part, Path: acc})
	}

	// If not truncated, assign exact column positions directly.
	if !strings.HasPrefix(displayPath, "…") {
		x := 0
		for i := range fullSegs {
			w := runewidth.StringWidth(fullSegs[i].Label)
			fullSegs[i].StartX = x
			fullSegs[i].EndX = x + w
			x += w
			if i < len(fullSegs)-1 && fullSegs[i].Label != "/" {
				x++ // '/' separator
			}
		}
		return fullSegs
	}

	// Truncated from left: match trailing segments against displayPath.
	tail := strings.TrimPrefix(displayPath, "…")
	tailParts := strings.Split(strings.TrimPrefix(tail, "/"), "/")
	if len(tailParts) == 0 || len(fullSegs) == 0 {
		return nil
	}

	// Align tailParts to the end of fullSegs.
	offset := len(fullSegs) - len(tailParts)
	if offset < 0 {
		offset = 0
	}
	x := runewidth.StringWidth("…")
	if strings.HasPrefix(tail, "/") {
		x++
	}
	var out []BreadcrumbSegment
	for i, label := range tailParts {
		segIdx := offset + i
		if segIdx >= len(fullSegs) {
			break
		}
		w := runewidth.StringWidth(label)
		out = append(out, BreadcrumbSegment{
			Label:  label,
			Path:   fullSegs[segIdx].Path,
			StartX: x,
			EndX:   x + w,
		})
		x += w + 1
	}
	return out
}

// SidebarRowToPlaceIndex maps a 0-based row offset inside renderSidebarPane to the
// corresponding index in places, or -1 if the row is a section header or blank spacer.
func SidebarRowToPlaceIndex(places []Place, row int) int {
	if row < 0 || len(places) == 0 {
		return -1
	}
	curRow := 0
	lastSection := ""
	for i, pl := range places {
		if pl.Section != lastSection {
			if lastSection != "" {
				if curRow == row {
					return -1 // blank separator row
				}
				curRow++
			}
			if curRow == row {
				return -1 // section header row
			}
			curRow++
			lastSection = pl.Section
		}
		if curRow == row {
			return i
		}
		curRow++
	}
	return -1
}

// EntryRowToPageIndex maps a 0-based row offset inside renderEntries (accounting for
// 5-item group spacer lines) to a 0-based index within the current page, or -1 for spacers.
func EntryRowToPageIndex(row int) int {
	if row < 0 {
		return -1
	}
	if row%6 == 5 {
		return -1
	}
	return (row/6)*5 + (row % 6)
}

func (m *Model) switchToTab(idx int) {
	if len(m.tabs) <= 1 || idx < 0 || idx >= len(m.tabs) || idx == m.activeTab {
		return
	}
	m.syncActiveTab()
	m.activeTab = idx
	m.restoreTab(m.tabs[m.activeTab])
	m.reloadDir()
	m.syncActiveTab()
}

func (m Model) tabBarHitTest(relX int) int {
	if len(m.tabs) <= 1 || relX < 0 {
		return -1
	}
	x := 0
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
		label := truncateToWidth(name, 14)
		pillText := m.styles.OffPill.Render(strings.Join([]string{string(rune('1' + i)), label}, ":"))
		if i >= 9 {
			pillText = m.styles.OffPill.Render(label)
		}
		w := lipgloss.Width(pillText)
		if relX >= x && relX < x+w {
			return i
		}
		x += w + 1
	}
	return -1
}

type browseLayout struct {
	originX     int
	originY     int
	frameW      int
	tabBarY     int // -1 if no tab bar
	breadcrumbY int
	bodyY       int
	bodyH       int
	sidebarW    int
	mainX       int
	mainW       int
}

func (m Model) computeBrowseLayout() browseLayout {
	fw := m.frameWidth()
	originX := 0
	if m.width > fw {
		originX = (m.width - fw) / 2
	}

	rendered := m.renderBrowseView()
	frameH := lipgloss.Height(rendered)
	originY := 0
	if m.height > frameH {
		originY = (m.height - frameH) / 2
	}

	y := 1 // headerZone (1 line)
	tabBarY := -1
	if len(m.tabs) > 1 {
		tabBarY = y
		y++
	}
	breadcrumbY := y + 1 // locationZone: top border (y), content (y+1), bottom border (y+2)
	y += 3
	y++ // spacer line

	bodyY := y
	paneH := m.maxEntryLines()
	if paneH > 23 {
		paneH = 23
	}
	if paneH < 10 {
		paneH = 10
	}

	sidebarW := 0
	mainX := 0
	mainW := fw
	if m.showSidebar && fw >= 64 {
		sidebarW = 22
		mainX = sidebarW + 2
		mainW = fw - sidebarW - 2
	}

	// Adjust mainX when Miller Columns shows a parent pane on the left.
	if m.previewPane && !m.dualPane && !m.agentPane.open && mainW >= 96 {
		parentW := mainW * 20 / 100
		if parentW < 16 {
			parentW = 16
		}
		previewW := mainW * 38 / 100
		if previewW < 26 {
			previewW = 26
		}
		mainX += parentW + 2
		mainW = mainW - parentW - previewW - 4
	}

	return browseLayout{
		originX:     originX,
		originY:     originY,
		frameW:      fw,
		tabBarY:     tabBarY,
		breadcrumbY: breadcrumbY,
		bodyY:       bodyY,
		bodyH:       paneH,
		sidebarW:    sidebarW,
		mainX:       mainX,
		mainW:       mainW,
	}
}

func (m Model) locationBreadcrumbPathWidth(frameW int) int {
	boxInnerWidth := frameW - 2
	if boxInnerWidth < 16 {
		boxInnerWidth = 16
	}
	textWidth := boxInnerWidth - 4
	if textWidth < 8 {
		textWidth = 8
	}
	pathWidth := textWidth
	if m.volFreeBytes > 0 && !IsRemotePath(m.currentDir) && textWidth >= 28 {
		freeW := lipgloss.Width(FormatSize(int64(m.volFreeBytes), false) + " free")
		if textWidth-freeW-2 >= 8 {
			pathWidth = textWidth - freeW - 2
		}
	}
	return pathWidth
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Scroll wheel works across all modal views too.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		delta := 1
		if msg.Button == tea.MouseButtonWheelUp {
			delta = -1
		}
		return m.handleMouseWheel(msg, delta)
	}

	// Only handle left-button press in browse view (ignore release/motion/prompts).
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if m.view != viewBrowse || m.promptKind != promptNone {
		return m, nil
	}

	lay := m.computeBrowseLayout()
	relX := msg.X - lay.originX
	relY := msg.Y - lay.originY
	if relX < 0 || relX >= lay.frameW || relY < 0 {
		return m, nil
	}

	// 1. Clickable Tab Bar
	if lay.tabBarY >= 0 && relY == lay.tabBarY {
		if idx := m.tabBarHitTest(relX); idx >= 0 {
			m.switchToTab(idx)
		}
		return m, nil
	}

	// 2. Clickable Breadcrumb Segments in Location Card
	if relY == lay.breadcrumbY && !IsRemotePath(m.currentDir) {
		pathWidth := m.locationBreadcrumbPathWidth(lay.frameW)
		// Breadcrumb text begins at relX = 3 (1 border + 2 padding).
		textX := relX - 3
		if textX >= 0 {
			for _, seg := range BuildBreadcrumbSegments(m.currentDir, pathWidth) {
				if textX >= seg.StartX && textX < seg.EndX {
					m.navigateTo(seg.Path)
					return m, nil
				}
			}
		}
		return m, nil
	}

	// 3. Clickable Sidebar Places
	if lay.sidebarW > 0 && relX < lay.sidebarW && relY >= lay.bodyY && relY < lay.bodyY+lay.bodyH {
		placeIdx := SidebarRowToPlaceIndex(m.sidebarPlaces, relY-lay.bodyY)
		if placeIdx >= 0 && placeIdx < len(m.sidebarPlaces) {
			m.sidebarCursor = placeIdx
			m.sidebarFocused = false
			m.navigateTo(m.sidebarPlaces[placeIdx].Path)
		}
		return m, nil
	}

	// 4. Clickable Main Directory Entries (single-click selects, double-click opens)
	if relX >= lay.mainX && relX < lay.mainX+lay.mainW && relY >= lay.bodyY {
		rowOffset := relY - lay.bodyY
		if m.dualPane && len(m.tabs) >= 2 {
			// Account for dual-pane box border + title line.
			rowOffset -= 2
		}
		pageIdx := EntryRowToPageIndex(rowOffset)
		if pageIdx < 0 {
			return m, nil
		}
		start, end := m.pageBounds()
		targetIdx := start + pageIdx
		if targetIdx >= start && targetIdx < end {
			m.sidebarFocused = false
			m.mode = modeCursor
			m.cursor = targetIdx

			now := time.Now()
			isDouble := m.mouseClick.lastDir == m.currentDir &&
				m.mouseClick.lastIdx == targetIdx &&
				now.Sub(m.mouseClick.lastTime) <= doubleClickWindow
			m.mouseClick = mouseClickState{
				lastTime: now,
				lastIdx:  targetIdx,
				lastDir:  m.currentDir,
			}
			if isDouble {
				m.mouseClick = mouseClickState{}
				if m.openEntry(targetIdx) {
					m.closeWatcher()
					return m, tea.Quit
				}
			}
		}
		return m, nil
	}

	return m, nil
}

func (m Model) handleMouseWheel(msg tea.MouseMsg, delta int) (tea.Model, tea.Cmd) {
	switch m.view {
	case viewDiskUsage:
		visibleRows := m.maxEntryLines() - 2
		if visibleRows < 5 {
			visibleRows = 5
		}
		m.diskUsage.cursor += delta
		m.clampDiskUsageCursor(visibleRows)
		return m, nil

	case viewPalette:
		visibleRows := m.maxEntryLines() - 2
		if visibleRows < 5 {
			visibleRows = 5
		}
		m.palette.cursor += delta
		m.clampPaletteCursor(visibleRows)
		return m, nil

	case viewSearch:
		if len(m.searchResults) > 0 {
			m.searchCursor += delta
			if m.searchCursor < 0 {
				m.searchCursor = 0
			}
			if m.searchCursor >= len(m.searchResults) {
				m.searchCursor = len(m.searchResults) - 1
			}
		}
		return m, nil

	case viewOpenWith:
		if len(m.openWith.filtered) > 0 {
			m.openWith.cursor += delta
			if m.openWith.cursor < 0 {
				m.openWith.cursor = 0
			}
			if m.openWith.cursor >= len(m.openWith.filtered) {
				m.openWith.cursor = len(m.openWith.filtered) - 1
			}
		}
		return m, nil

	case viewBrowse:
		if m.promptKind != promptNone {
			return m, nil
		}
		lay := m.computeBrowseLayout()
		relX := msg.X - lay.originX
		if lay.sidebarW > 0 && relX >= 0 && relX < lay.sidebarW && len(m.sidebarPlaces) > 0 {
			m.sidebarCursor = (m.sidebarCursor + delta + len(m.sidebarPlaces)) % len(m.sidebarPlaces)
			return m, nil
		}
		if m.mode == modeCursor {
			m.moveCursor(delta)
			return m, nil
		}
		// In Hint mode, wheel paginates when multiple pages exist, otherwise moves cursor.
		if m.totalPages() > 1 {
			if delta > 0 {
				m.nextPage()
			} else {
				m.prevPage()
			}
			return m, nil
		}
		if len(m.entries) > 0 {
			m.mode = modeCursor
			m.moveCursor(delta)
		}
		return m, nil
	}
	return m, nil
}
