package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// VolumeFreeSpace returns the available and total bytes on the filesystem containing dir.
func VolumeFreeSpace(dir string) (freeBytes, totalBytes uint64, err error) {
	if dir == "" || IsRemotePath(dir) {
		return 0, 0, fmt.Errorf("not a local directory")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)
	return st.Bavail * bsize, st.Blocks * bsize, nil
}

// DiskUsageEntry represents a file or folder in the recursive Disk Usage cleanup view.
type DiskUsageEntry struct {
	Name      string
	RelPath   string
	Path      string
	Size      int64
	FileCount int
	IsDir     bool
}

// DiskUsageScan holds the result of a single recursive disk-usage walk of rootDir.
type DiskUsageScan struct {
	RootDir      string
	TotalBytes   int64
	FileCount    int
	Children     []DiskUsageEntry // Immediate children with recursive sizes, sorted largest-first
	LargestFiles []DiskUsageEntry // Top individual files recursively, sorted largest-first
	Truncated    bool
}

type diskUsageViewMode int

const (
	duModeTree diskUsageViewMode = iota
	duModeLargestFiles
)

type diskUsageState struct {
	rootDir      string
	mode         diskUsageViewMode
	loading      bool
	seq          int
	scan         DiskUsageScan
	cursor       int
	scroll       int
	confirmTrash bool
	statusMsg    string
	errMsg       string
}

type diskUsageScanDoneMsg struct {
	seq  int
	scan DiskUsageScan
	err  error
}

type folderSizesDoneMsg struct {
	seq   int
	dir   string
	sizes map[string]int64
}

// ScanDiskUsage walks rootDir once to compute immediate-child recursive sizes and
// the largest individual files, both sorted largest-first.
func ScanDiskUsage(rootDir string, maxVisited int) (DiskUsageScan, error) {
	if maxVisited <= 0 {
		maxVisited = 100000
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return DiskUsageScan{}, err
	}
	topEntries, err := os.ReadDir(absRoot)
	if err != nil {
		return DiskUsageScan{}, err
	}

	childMap := make(map[string]*DiskUsageEntry, len(topEntries))
	for _, de := range topEntries {
		name := de.Name()
		full := filepath.Join(absRoot, name)
		isSymlink := de.Type()&os.ModeSymlink != 0
		isDir := de.IsDir() && !isSymlink
		var sz int64
		fc := 0
		if !isDir {
			if info, infoErr := de.Info(); infoErr == nil {
				sz = info.Size()
				fc = 1
			}
		}
		childMap[name] = &DiskUsageEntry{
			Name:      name,
			RelPath:   name,
			Path:      full,
			Size:      sz,
			FileCount: fc,
			IsDir:     isDir,
		}
	}

	scan := DiskUsageScan{RootDir: absRoot}
	var allFiles []DiskUsageEntry
	visited := 0

	for _, child := range childMap {
		if !child.IsDir {
			scan.TotalBytes += child.Size
			scan.FileCount += child.FileCount
			if child.Size > 0 {
				allFiles = append(allFiles, *child)
			}
			continue
		}

		var dirBytes int64
		var dirFiles int
		_ = filepath.WalkDir(child.Path, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			visited++
			if visited > maxVisited {
				scan.Truncated = true
				return fs.SkipAll
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				return nil
			}
			sz := info.Size()
			dirBytes += sz
			dirFiles++
			if sz > 0 {
				rel, relErr := filepath.Rel(absRoot, path)
				if relErr != nil {
					rel = d.Name()
				}
				allFiles = append(allFiles, DiskUsageEntry{
					Name:      d.Name(),
					RelPath:   filepath.ToSlash(rel),
					Path:      path,
					Size:      sz,
					FileCount: 1,
					IsDir:     false,
				})
			}
			return nil
		})
		child.Size = dirBytes
		child.FileCount = dirFiles
		scan.TotalBytes += dirBytes
		scan.FileCount += dirFiles
	}

	children := make([]DiskUsageEntry, 0, len(childMap))
	for _, c := range childMap {
		children = append(children, *c)
	}
	sort.SliceStable(children, func(i, j int) bool {
		if children[i].Size != children[j].Size {
			return children[i].Size > children[j].Size
		}
		return strings.ToLower(children[i].Name) < strings.ToLower(children[j].Name)
	})
	scan.Children = children

	sort.SliceStable(allFiles, func(i, j int) bool {
		if allFiles[i].Size != allFiles[j].Size {
			return allFiles[i].Size > allFiles[j].Size
		}
		return allFiles[i].RelPath < allFiles[j].RelPath
	})
	if len(allFiles) > 100 {
		allFiles = allFiles[:100]
	}
	scan.LargestFiles = allFiles

	return scan, nil
}

// RenderUsageBar draws a compact proportional block bar of width cells.
func RenderUsageBar(part, total int64, width int) string {
	if width <= 0 {
		return ""
	}
	filled := 0
	if total > 0 && part > 0 {
		filled = int((float64(part)/float64(total))*float64(width) + 0.5)
		if filled > width {
			filled = width
		}
		if filled == 0 {
			filled = 1
		}
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func (m *Model) refreshVolumeFreeSpace() {
	if IsRemotePath(m.currentDir) {
		m.volFreeBytes = 0
		m.volTotalBytes = 0
		return
	}
	fn := m.volFreeSpaceFn
	if fn == nil {
		fn = VolumeFreeSpace
	}
	free, total, err := fn(m.currentDir)
	if err != nil {
		m.volFreeBytes = 0
		m.volTotalBytes = 0
		return
	}
	m.volFreeBytes = free
	m.volTotalBytes = total
}

func (m *Model) startFolderSizesCalc() tea.Cmd {
	if IsRemotePath(m.currentDir) {
		m.statusMsg = "Folder size calculation is only available for local directories"
		return nil
	}
	var dirs []string
	for _, e := range m.allEntries {
		if e.IsDir && !e.IsBrokenSymlink {
			dirs = append(dirs, e.Path)
		}
	}
	if len(dirs) == 0 {
		m.statusMsg = "No subfolders to calculate"
		return nil
	}

	m.folderSizeSeq++
	seq := m.folderSizeSeq
	dir := m.currentDir
	m.folderSizesLoading = true
	m.errMsg = ""
	m.statusMsg = fmt.Sprintf("Calculating sizes for %d folder(s)…", len(dirs))

	calcFn := m.calcDirSizeFn
	if calcFn == nil {
		calcFn = CalcDirSize
	}
	return func() tea.Msg {
		sizes := make(map[string]int64, len(dirs))
		for _, d := range dirs {
			b, _ := calcFn(d)
			sizes[filepath.Clean(d)] = b
		}
		return folderSizesDoneMsg{
			seq:   seq,
			dir:   dir,
			sizes: sizes,
		}
	}
}

func (m Model) handleFolderSizesDone(msg folderSizesDoneMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.folderSizeSeq {
		return m, nil
	}
	m.folderSizesLoading = false
	if m.folderSizes == nil {
		m.folderSizes = make(map[string]int64, len(msg.sizes))
	}
	for k, v := range msg.sizes {
		m.folderSizes[k] = v
	}
	if filepath.Clean(m.currentDir) == filepath.Clean(msg.dir) {
		for i := range m.allEntries {
			if m.allEntries[i].IsDir {
				if sz, ok := m.folderSizes[filepath.Clean(m.allEntries[i].Path)]; ok {
					m.allEntries[i].Size = sz
				}
			}
		}
		m.applySort()
		m.statusMsg = fmt.Sprintf("Calculated sizes for %d folder(s)", len(msg.sizes))
	}
	return m, nil
}

func (m *Model) openDiskUsageView(dir string) tea.Cmd {
	if IsRemotePath(dir) {
		m.errMsg = "Disk usage cleanup view is only available for local directories"
		return nil
	}
	m.view = viewDiskUsage
	m.diskUsage.rootDir = filepath.Clean(dir)
	m.diskUsage.loading = true
	m.diskUsage.cursor = 0
	m.diskUsage.scroll = 0
	m.diskUsage.confirmTrash = false
	m.diskUsage.errMsg = ""
	m.diskUsage.statusMsg = ""
	m.diskUsage.seq++
	seq := m.diskUsage.seq

	scanFn := m.scanDiskUsageFn
	if scanFn == nil {
		scanFn = func(d string) (DiskUsageScan, error) {
			return ScanDiskUsage(d, 100000)
		}
	}
	targetDir := m.diskUsage.rootDir
	return func() tea.Msg {
		scan, err := scanFn(targetDir)
		return diskUsageScanDoneMsg{
			seq:  seq,
			scan: scan,
			err:  err,
		}
	}
}

func (m Model) handleDiskUsageScanDone(msg diskUsageScanDoneMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.diskUsage.seq {
		return m, nil
	}
	m.diskUsage.loading = false
	if msg.err != nil {
		m.diskUsage.errMsg = fmt.Sprintf("Scan failed: %v", msg.err)
		return m, nil
	}
	m.diskUsage.scan = msg.scan
	m.diskUsage.cursor = 0
	m.diskUsage.scroll = 0
	m.diskUsage.errMsg = ""

	// Cache computed folder sizes back into browse view too!
	if m.folderSizes == nil {
		m.folderSizes = make(map[string]int64)
	}
	for _, c := range msg.scan.Children {
		if c.IsDir {
			m.folderSizes[filepath.Clean(c.Path)] = c.Size
		}
	}
	return m, nil
}

func (m Model) activeDiskUsageItems() []DiskUsageEntry {
	if m.diskUsage.mode == duModeLargestFiles {
		return m.diskUsage.scan.LargestFiles
	}
	return m.diskUsage.scan.Children
}

func (m *Model) clampDiskUsageCursor(visibleRows int) {
	items := m.activeDiskUsageItems()
	if len(items) == 0 {
		m.diskUsage.cursor = 0
		m.diskUsage.scroll = 0
		return
	}
	if m.diskUsage.cursor < 0 {
		m.diskUsage.cursor = 0
	}
	if m.diskUsage.cursor >= len(items) {
		m.diskUsage.cursor = len(items) - 1
	}
	if visibleRows < 1 {
		visibleRows = 12
	}
	if m.diskUsage.cursor < m.diskUsage.scroll {
		m.diskUsage.scroll = m.diskUsage.cursor
	}
	if m.diskUsage.cursor >= m.diskUsage.scroll+visibleRows {
		m.diskUsage.scroll = m.diskUsage.cursor - visibleRows + 1
	}
}

func (m Model) updateDiskUsage(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	items := m.activeDiskUsageItems()
	visibleRows := m.maxEntryLines() - 2
	if visibleRows < 5 {
		visibleRows = 5
	}

	if m.diskUsage.confirmTrash {
		switch key {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "Y", "enter":
			m.diskUsage.confirmTrash = false
			if m.diskUsage.cursor >= 0 && m.diskUsage.cursor < len(items) {
				target := items[m.diskUsage.cursor]
				trash := m.trashFn
				if trash == nil {
					trash = MoveToTrashWithRecord
				}
				trashedPath, err := trash(target.Path)
				if err != nil {
					m.diskUsage.errMsg = fmt.Sprintf("Trash failed for %q: %v", target.Name, err)
					return m, nil
				}
				if trashedPath != "" {
					m.recordTrashedItem(trashedPath, target.Path)
				}
				// Remove from both lists and adjust totalBytes.
				m.diskUsage.scan.TotalBytes -= target.Size
				if m.diskUsage.scan.TotalBytes < 0 {
					m.diskUsage.scan.TotalBytes = 0
				}
				cleanTarget := filepath.Clean(target.Path)
				filteredChildren := m.diskUsage.scan.Children[:0]
				for _, c := range m.diskUsage.scan.Children {
					if filepath.Clean(c.Path) != cleanTarget {
						filteredChildren = append(filteredChildren, c)
					}
				}
				m.diskUsage.scan.Children = filteredChildren

				filteredFiles := m.diskUsage.scan.LargestFiles[:0]
				for _, f := range m.diskUsage.scan.LargestFiles {
					if !IsPathInsideDir(f.Path, cleanTarget) {
						filteredFiles = append(filteredFiles, f)
					}
				}
				m.diskUsage.scan.LargestFiles = filteredFiles

				delete(m.folderSizes, cleanTarget)
				m.clampDiskUsageCursor(visibleRows)
				m.refreshVolumeFreeSpace()
				m.refreshSidebarPlaces()
				m.diskUsage.errMsg = ""
				m.diskUsage.statusMsg = fmt.Sprintf("Moved %q to Trash (freed %s)", target.Name, FormatSize(target.Size, false))
			}
			return m, nil
		case "n", "N", "esc", "q":
			m.diskUsage.confirmTrash = false
			return m, nil
		}
		return m, nil
	}

	m.diskUsage.statusMsg = ""
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "q", "ctrl+d":
		m.view = viewBrowse
		m.reloadDir()
		return m, nil
	case "up", "k":
		if m.diskUsage.cursor > 0 {
			m.diskUsage.cursor--
			m.clampDiskUsageCursor(visibleRows)
		}
		return m, nil
	case "down", "j":
		if m.diskUsage.cursor < len(items)-1 {
			m.diskUsage.cursor++
			m.clampDiskUsageCursor(visibleRows)
		}
		return m, nil
	case "g", "home":
		m.diskUsage.cursor = 0
		m.clampDiskUsageCursor(visibleRows)
		return m, nil
	case "G", "end":
		if len(items) > 0 {
			m.diskUsage.cursor = len(items) - 1
			m.clampDiskUsageCursor(visibleRows)
		}
		return m, nil
	case "tab", "f":
		if m.diskUsage.mode == duModeTree {
			m.diskUsage.mode = duModeLargestFiles
		} else {
			m.diskUsage.mode = duModeTree
		}
		m.diskUsage.cursor = 0
		m.diskUsage.scroll = 0
		return m, nil
	case "enter", "l", "right":
		if m.diskUsage.cursor >= 0 && m.diskUsage.cursor < len(items) {
			target := items[m.diskUsage.cursor]
			if target.IsDir {
				return m, m.openDiskUsageView(target.Path)
			}
			// Jump to containing folder in browse view and highlight the file.
			m.view = viewBrowse
			m.navigateTo(filepath.Dir(target.Path))
			m.mode = modeCursor
			m.selectEntryByPath(target.Path)
			return m, nil
		}
		return m, nil
	case "h", "left", "backspace":
		parent := ParentDir(m.diskUsage.rootDir)
		if parent != m.diskUsage.rootDir {
			return m, m.openDiskUsageView(parent)
		}
		return m, nil
	case "d", "delete":
		if m.diskUsage.cursor >= 0 && m.diskUsage.cursor < len(items) {
			m.diskUsage.confirmTrash = true
		}
		return m, nil
	case "w":
		if m.diskUsage.cursor >= 0 && m.diskUsage.cursor < len(items) {
			m.triggerQuickLook(items[m.diskUsage.cursor].Path)
		}
		return m, nil
	case "o", "O":
		m.view = viewBrowse
		if m.diskUsage.cursor >= 0 && m.diskUsage.cursor < len(items) {
			target := items[m.diskUsage.cursor]
			dir := target.Path
			if !target.IsDir {
				dir = filepath.Dir(target.Path)
			}
			m.navigateTo(dir)
			if !target.IsDir {
				m.mode = modeCursor
				m.selectEntryByPath(target.Path)
			}
		} else {
			m.navigateTo(m.diskUsage.rootDir)
		}
		return m, nil
	case "r":
		return m, m.openDiskUsageView(m.diskUsage.rootDir)
	}
	return m, nil
}

func (m Model) renderDiskUsageView() string {
	fw := m.frameWidth()
	du := m.diskUsage

	modePill := m.styles.ModePill.Render("FOLDERS")
	if du.mode == duModeLargestFiles {
		modePill = m.styles.CursorPill.Render("LARGEST FILES")
	}
	var pills []string
	pills = append(pills, modePill)
	if m.volFreeBytes > 0 {
		pills = append(pills, m.styles.PagePill.Render(FormatSize(int64(m.volFreeBytes), false)+" FREE"))
	}
	header := renderSplitLine(
		m.styles.AppTitle.Render("hummingbird")+m.styles.Muted.Render("  ·  Disk Usage"),
		strings.Join(pills, " "),
		fw,
	)

	summary := fmt.Sprintf("%s  ·  Total: %s (%d files)",
		truncatePathLeft(shortenHomePath(du.rootDir), max(fw-36, 16)),
		FormatSize(du.scan.TotalBytes, false),
		du.scan.FileCount,
	)
	if du.scan.Truncated {
		summary += " [partial]"
	}
	boxInnerW := fw - 2
	if boxInnerW < 16 {
		boxInnerW = 16
	}
	locationCard := m.styles.LocationBox.Width(boxInnerW).Render(m.styles.PathCurrent.Render(summary))

	visibleRows := m.maxEntryLines() - 2
	if visibleRows < 5 {
		visibleRows = 5
	}

	items := m.activeDiskUsageItems()
	var body string
	switch {
	case du.loading:
		body = "  " + m.styles.Muted.Render("Scanning disk usage…")
	case len(items) == 0:
		body = "  " + m.styles.Empty.Render("(empty)")
	default:
		end := du.scroll + visibleRows
		if end > len(items) {
			end = len(items)
		}
		barW := 10
		if fw < 64 {
			barW = 6
		}
		// Layout: lead(2) + size(8) + space(1) + pct(5) + space(1) + bar(barW) + space(2) + name
		nameMax := fw - (2 + 8 + 1 + 5 + 1 + barW + 2)
		if nameMax < 10 {
			nameMax = 10
		}

		rows := make([]string, 0, end-du.scroll)
		for i := du.scroll; i < end; i++ {
			it := items[i]
			isSel := i == du.cursor
			lead := "  "
			if isSel {
				lead = m.styles.CursorMarker.Render("▸") + " "
			}
			sizeStr := fmt.Sprintf("%8s", FormatSize(it.Size, false))
			pct := 0.0
			if du.scan.TotalBytes > 0 {
				pct = (float64(it.Size) / float64(du.scan.TotalBytes)) * 100.0
			}
			pctStr := fmt.Sprintf("%4.0f%%", pct)
			bar := RenderUsageBar(it.Size, du.scan.TotalBytes, barW)

			displayName := it.Name
			if it.IsDir {
				displayName += "/"
			}
			if du.mode == duModeLargestFiles {
				displayName = it.RelPath
			}
			displayName = truncateToWidth(displayName, nameMax)

			var styledName string
			if it.IsDir {
				styledName = m.styles.Dir.Render(displayName)
			} else {
				styledName = m.styles.File.Render(displayName)
			}

			row := lead + m.styles.Meta.Render(sizeStr+" "+pctStr) + " " + m.styles.KeyBadge.Render(bar) + "  " + styledName
			if isSel {
				row = m.styles.CursorRow.Width(fw).Render(row)
			}
			rows = append(rows, row)
		}
		body = strings.Join(rows, "\n")
	}

	divider := renderDivider(m.styles.Divider, fw)

	var statusLine string
	if du.confirmTrash && du.cursor >= 0 && du.cursor < len(items) {
		target := items[du.cursor]
		lbl := fmt.Sprintf("Move %q (%s) to Trash?  ", target.Name, FormatSize(target.Size, false))
		hint := m.styles.FooterKey.Render("y/Enter)") + " Confirm  •  " + m.styles.FooterKey.Render("n/Esc)") + " Cancel"
		statusLine = m.styles.Error.Render(lbl) + m.styles.Footer.Render(hint)
	} else if du.errMsg != "" {
		statusLine = m.styles.Error.Render(truncateToWidth(du.errMsg, fw))
	} else if du.statusMsg != "" {
		statusLine = m.styles.ActivePill.Render("✓") + " " + m.styles.Muted.Render(truncateToWidth(du.statusMsg, fw-4))
	}

	footerParts := []string{
		m.styles.FooterKey.Render("Enter/←)") + " Drill/Up",
		m.styles.FooterKey.Render("Tab/f)") + " Files/Folders",
		m.styles.FooterKey.Render("d)") + " Trash",
		m.styles.FooterKey.Render("o)") + " Open",
		m.styles.FooterKey.Render("r)") + " Rescan",
		m.styles.FooterKey.Render("Esc/q)") + " Back",
	}
	footer := m.styles.Footer.Render(strings.Join(footerParts, "  •  "))

	parts := []string{header, locationCard, "", body, "", divider}
	if statusLine != "" {
		parts = append(parts, statusLine)
	}
	parts = append(parts, footer)

	assembled := lipgloss.JoinVertical(lipgloss.Left, parts...)
	return renderFrame(m.styles.Renderer, fw, assembled)
}
