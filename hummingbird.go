package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const hintKeys = "asdfghjkl;zxcvbnm,./"

type viewMode int

const (
	viewBrowse viewMode = iota
	viewSettings
	viewSearch
	viewInspector
	viewOpenWith
	viewDiskUsage
	viewPalette
)

type inputMode int

const (
	modeHint inputMode = iota
	modeCursor
)

// Model holds all application state for the Bubble Tea TUI.
type Model struct {
	currentDir          string
	allEntries          []Entry
	entries             []Entry
	filterQuery         string
	showHidden          bool
	showHints           bool
	sortField           SortField
	sortDesc            bool
	foldersFirst        bool
	iconMode            IconMode
	previewPane         bool
	showSidebar         bool
	sidebarFocused      bool
	sidebarCursor       int
	sidebarPlaces       []Place
	frecency            *FrecencyStore
	frecencyPath        string
	tabs                []TabState
	activeTab           int
	dualPane            bool
	gitStatus           map[string]string
	inspector             inspectorState
	openWith              openWithState
	agentPane             agentPaneState
	previewThumb          previewThumbState
	diskUsage             diskUsageState
	palette               paletteState
	mouseClick            mouseClickState
	volFreeBytes          uint64
	volTotalBytes         uint64
	volFreeSpaceFn        func(dir string) (uint64, uint64, error)
	folderSizes           map[string]int64
	folderSizesLoading    bool
	folderSizeSeq         int
	calcDirSizeFn         func(dir string) (int64, int)
	scanDiskUsageFn       func(dir string) (DiskUsageScan, error)
	imageProtoFn          func() TermImageProtocol
	generateThumbFn       func(srcPath string, maxPx int) ([]byte, int, int, error)
	quickLookFn           func(path string) error
	openFn              func(path string) error
	discoverAppsFn      func(path string) ([]AppCandidate, error)
	openWithAppFn       func(appPath, targetPath string) error
	revealFn            func(path string) error
	copyPathFn            func(text string) error
	copyFileFn            func(path string) error
	dragOutFn             func(paths []string) error
	readSystemClipboardFn func() (SystemClipboardContent, error)
	cloudDownloadFn       func(path string) error
	cloudEvictFn        func(path string) error
	mountImageFn        func(path string) (string, error)
	ejectVolumeFn       func(path string) (bool, error)
	resolveAgentBinFn   func(configured string) string
	execAgentFn         func(spec AgentLaunchSpec) tea.Cmd
	streamAgentFn       func(ctx context.Context, runID int, spec AgentLaunchSpec) <-chan tea.Msg
	fs                    *RouterFS
	watcher               *DirWatcher
	lastLocalDir          string
	config              Config
	configPath          string
	settingsCursor      int
	settingsStatus      string
	settingsErr         string
	promptKind          promptKind
	promptText          []rune
	promptPos           int
	promptTarget        Entry
	promptTargets       []Entry
	marked              map[string]bool
	clipboardMode       clipboardMode
	clipboardPaths      []string
	paste               pasteState
	undoStack           []undoAction
	searchMode          searchMode
	searchQuery         []rune
	searchPos           int
	searchCursor        int
	searchRespectIgnore bool
	searchScopeDirOnly  bool
	searchLoading       bool
	searchErr           string
	searchSeq           int
	searchAllFiles      []SearchResult
	searchResults       []SearchResult
	spotlightFn         func(query, scopeDir string) ([]SearchResult, error)
	statusMsg           string
	trashFn             func(string) (string, error)
	trashDir            string
	trashStore          *TrashStore
	trashStorePath      string
	emptyTrashFn        func(trashDir string) (int, error)
	restoreTrashFn      func(trashPath, targetPath string) (string, error)
	history             []string
	historyIdx          int
	prevDir             string
	selectedFile        string
	selectedLine        int
	errMsg              string
	view                viewMode
	mode                inputMode
	page                int
	cursor              int
	width               int
	height              int
	styles              Styles
}

// NewModel initializes a Model starting in startDir with default in-memory settings.
func NewModel(startDir string, styles Styles) Model {
	return NewModelWithConfig(startDir, DefaultConfig(), "", styles)
}

// NewModelWithConfig initializes a Model hydrated from cfg and wired to persist to configPath.
func NewModelWithConfig(startDir string, cfg Config, configPath string, styles Styles) Model {
	frecPath := ""
	trashStorePath := ""
	if configPath != "" {
		frecPath = filepath.Join(filepath.Dir(configPath), "frecency.json")
		trashStorePath = filepath.Join(filepath.Dir(configPath), "trash_history.json")
	}
	frec := LoadFrecency(frecPath)
	trashStore := LoadTrashStore(trashStorePath)

	m := Model{
		currentDir:     startDir,
		lastLocalDir:   startDir,
		showHidden:     cfg.ShowHidden,
		showHints:      cfg.ShowHints,
		sortField:      ParseSortField(cfg.SortBy),
		sortDesc:       cfg.SortDesc,
		foldersFirst:   cfg.FoldersFirst,
		iconMode:       ParseIconMode(cfg.Icons),
		previewPane:    cfg.PreviewPane,
		fs:             NewRouterFS(nil),
		watcher:        NewDirWatcher(150 * time.Millisecond),
		frecency:       frec,
		frecencyPath:   frecPath,
		trashStore:     trashStore,
		trashStorePath: trashStorePath,
		config:         cfg,
		configPath:     configPath,
		history:        []string{startDir},
		historyIdx:     0,
		view:           viewBrowse,
		mode:           modeHint,
		styles:         styles,
	}
	m.reloadDir()
	m.syncActiveTab()
	m.refreshSidebarPlaces()
	return m
}

func (m Model) toConfig() Config {
	cfg := m.config
	cfg.ShowHidden = m.showHidden
	cfg.ShowHints = m.showHints
	cfg.FoldersFirst = m.foldersFirst
	cfg.SortBy = m.sortField.ConfigValue()
	cfg.SortDesc = m.sortDesc
	cfg.Icons = m.iconMode.ConfigValue()
	cfg.PreviewPane = m.previewPane
	return cfg
}

func (m *Model) saveConfig() {
	m.config = m.toConfig()
	if m.configPath == "" {
		m.settingsStatus = "Updated (in-memory)"
		m.settingsErr = ""
		return
	}
	if err := SaveConfig(m.configPath, m.config); err != nil {
		m.settingsErr = fmt.Sprintf("Save failed: %v", err)
		m.settingsStatus = ""
		return
	}
	m.settingsErr = ""
	m.settingsStatus = "Saved to " + shortenHomePath(m.configPath)
}

func (m *Model) applyConfig(cfg Config) {
	m.config = cfg
	m.showHidden = cfg.ShowHidden
	m.showHints = cfg.ShowHints
	m.sortField = ParseSortField(cfg.SortBy)
	m.sortDesc = cfg.SortDesc
	m.foldersFirst = cfg.FoldersFirst
	m.iconMode = ParseIconMode(cfg.Icons)
	m.previewPane = cfg.PreviewPane
	m.reloadDir()
}

func (m Model) activeFS() *RouterFS {
	if m.fs != nil {
		return m.fs
	}
	return NewRouterFS(nil)
}

// ResultPath returns the path to emit on stdout when Hummingbird exits:
// the selected local file path (with ":line" suffix for grep line jumps) if a file was
// chosen, otherwise the current (or last local) directory.
func (m Model) ResultPath() string {
	if m.selectedFile != "" && !IsRemotePath(m.selectedFile) {
		if m.selectedLine > 0 {
			return fmt.Sprintf("%s:%d", m.selectedFile, m.selectedLine)
		}
		return m.selectedFile
	}
	if IsRemotePath(m.currentDir) && m.lastLocalDir != "" {
		return m.lastLocalDir
	}
	return m.currentDir
}

func (m Model) frameWidth() int {
	if (m.previewPane || m.showSidebar || m.dualPane || m.agentPane.open) && m.view == viewBrowse {
		return responsiveFrameWidth(m.width, 128, minFrameWidth)
	}
	return responsiveFrameWidth(m.width, defaultFrameWidth, minFrameWidth)
}

func (m Model) maxEntryLines() int {
	height := m.height
	if height <= 0 {
		// Default large enough to fit a full 20-item page (20 rows + 3 group spacers = 23 lines).
		return 23
	}
	// Chrome budget: header(1) + locationCard(3) + spacers(2) + divider(1) + status(1) + footer(1) + margin(2)
	maxLines := height - 11
	if maxLines < 5 {
		maxLines = 5
	}
	return maxLines
}

// pageSize returns how many entries fit on a single page, capped at len(hintKeys) (20)
// and bounded by the available terminal height (accounting for 5-item group spacer lines).
func (m Model) pageSize() int {
	maxLines := m.maxEntryLines()
	capItems := len(hintKeys)
	best := 1
	for n := 1; n <= capItems; n++ {
		linesNeeded := n + (n-1)/5
		if linesNeeded > maxLines {
			break
		}
		best = n
	}
	return best
}

func (m Model) totalPages() int {
	if len(m.entries) == 0 {
		return 1
	}
	ps := m.pageSize()
	return (len(m.entries) + ps - 1) / ps
}

func (m Model) pageBounds() (start, end int) {
	if len(m.entries) == 0 {
		return 0, 0
	}
	ps := m.pageSize()
	start = m.page * ps
	if start >= len(m.entries) {
		start = (m.totalPages() - 1) * ps
	}
	end = start + ps
	if end > len(m.entries) {
		end = len(m.entries)
	}
	return start, end
}

func (m *Model) clampPagination() {
	if len(m.entries) == 0 {
		m.page = 0
		m.cursor = 0
		return
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.entries) {
		m.cursor = len(m.entries) - 1
	}
	total := m.totalPages()
	if m.page < 0 {
		m.page = 0
	}
	if m.page >= total {
		m.page = total - 1
	}
	if m.mode == modeCursor {
		m.page = m.cursor / m.pageSize()
	}
}

func (m *Model) applySort() {
	SortEntries(m.allEntries, m.sortField, m.sortDesc, m.foldersFirst)
	m.applyFilter()
}

func (m *Model) applyFilter() {
	m.entries = FilterEntries(m.allEntries, m.filterQuery)
	m.clampPagination()
}

func (m *Model) cycleSortField() {
	m.sortField = m.sortField.Next()
	// Default to newest-first for Modified and largest-first for Size.
	m.sortDesc = m.sortField == sortModified || m.sortField == sortSize
	m.applySort()
}

func (m *Model) reloadDir() {
	entries, err := m.activeFS().List(m.currentDir, m.showHidden)
	if err != nil {
		m.allEntries = nil
		m.entries = nil
		m.page = 0
		m.cursor = 0
		m.errMsg = fmt.Sprintf("Error reading directory: %v", err)
		return
	}
	m.allEntries = entries
	if len(m.folderSizes) > 0 {
		for i := range m.allEntries {
			if m.allEntries[i].IsDir {
				if sz, ok := m.folderSizes[filepath.Clean(m.allEntries[i].Path)]; ok {
					m.allEntries[i].Size = sz
				}
			}
		}
	}
	if IsRemotePath(m.currentDir) {
		m.gitStatus = nil
	} else {
		m.lastLocalDir = m.currentDir
		m.gitStatus = LoadGitStatus(m.currentDir)
	}
	m.refreshVolumeFreeSpace()
	m.errMsg = ""
	m.applySort()
}

func (m *Model) loadDir(dir string) bool {
	entries, err := m.activeFS().List(dir, m.showHidden)
	if err != nil {
		m.errMsg = fmt.Sprintf("Cannot open %s: %v", dir, err)
		return false
	}
	m.currentDir = dir
	m.allEntries = entries
	m.folderSizesLoading = false
	if len(m.folderSizes) > 0 {
		for i := range m.allEntries {
			if m.allEntries[i].IsDir {
				if sz, ok := m.folderSizes[filepath.Clean(m.allEntries[i].Path)]; ok {
					m.allEntries[i].Size = sz
				}
			}
		}
	}
	if IsRemotePath(dir) {
		m.gitStatus = nil
	} else {
		m.lastLocalDir = dir
		m.gitStatus = LoadGitStatus(dir)
	}
	m.refreshVolumeFreeSpace()
	m.syncWatcher()
	m.filterQuery = ""
	m.page = 0
	m.cursor = 0
	m.errMsg = ""
	m.applySort()
	return true
}

func (m *Model) navigateTo(dir string) {
	if dir == m.currentDir {
		return
	}
	prev := m.currentDir
	if !m.loadDir(dir) {
		return
	}
	m.prevDir = prev
	if m.historyIdx < len(m.history)-1 {
		m.history = m.history[:m.historyIdx+1]
	}
	m.history = append(m.history, dir)
	m.historyIdx = len(m.history) - 1
	if m.frecency != nil && !IsRemotePath(dir) {
		m.frecency.Record(dir, time.Now())
		if m.frecencyPath != "" {
			_ = SaveFrecency(m.frecencyPath, m.frecency)
		}
		m.refreshSidebarPlaces()
	}
	m.syncActiveTab()
}

func (m *Model) goBack() {
	if m.historyIdx <= 0 {
		return
	}
	target := m.history[m.historyIdx-1]
	prev := m.currentDir
	if m.loadDir(target) {
		m.prevDir = prev
		m.historyIdx--
	}
}

func (m *Model) goForward() {
	if m.historyIdx >= len(m.history)-1 {
		return
	}
	target := m.history[m.historyIdx+1]
	prev := m.currentDir
	if m.loadDir(target) {
		m.prevDir = prev
		m.historyIdx++
	}
}

func (m *Model) goHome() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		m.errMsg = "Cannot determine home directory"
		return
	}
	m.navigateTo(home)
}

func (m *Model) goPrevDir() {
	if m.prevDir == "" {
		return
	}
	m.navigateTo(m.prevDir)
}

func (m *Model) openEntry(idx int) (quit bool) {
	if idx < 0 || idx >= len(m.entries) {
		return false
	}
	entry := m.entries[idx]
	if entry.IsDir {
		m.navigateTo(entry.Path)
		return false
	}
	if IsRemotePath(entry.Path) {
		m.statusMsg = fmt.Sprintf("Remote file %q — press Y to copy to a local folder", entry.Name)
		return false
	}
	m.selectedFile = entry.Path
	return true
}

func (m *Model) nextPage() {
	if m.page < m.totalPages()-1 {
		m.page++
		start, _ := m.pageBounds()
		m.cursor = start
	}
}

func (m *Model) prevPage() {
	if m.page > 0 {
		m.page--
		start, _ := m.pageBounds()
		m.cursor = start
	}
}

func (m *Model) moveCursor(delta int) {
	if len(m.entries) == 0 {
		return
	}
	m.cursor += delta
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.entries) {
		m.cursor = len(m.entries) - 1
	}
	m.page = m.cursor / m.pageSize()
}

func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if thumbCmd := m.maybeLoadPreviewThumb(); thumbCmd != nil {
		cmds = append(cmds, thumbCmd)
	}
	if watchCmd := m.startWatcherCmd(); watchCmd != nil {
		cmds = append(cmds, watchCmd)
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func withPreviewThumb(updated tea.Model, cmd tea.Cmd) (tea.Model, tea.Cmd) {
	um, ok := updated.(Model)
	if !ok {
		return updated, cmd
	}
	thumbCmd := um.maybeLoadPreviewThumb()
	if thumbCmd == nil {
		return um, cmd
	}
	if cmd == nil {
		return um, thumbCmd
	}
	return um, tea.Batch(cmd, thumbCmd)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.clampPagination()
		return withPreviewThumb(m, nil)

	case bulkRenameDoneMsg:
		return m.handleBulkRenameDone(msg)

	case agentDoneMsg:
		return m.handleAgentDone(msg)

	case agentStreamEventMsg:
		return m.handleAgentStreamEvent(msg)

	case agentStreamDoneMsg:
		return m.handleAgentStreamDone(msg)

	case agentSpinnerTickMsg:
		return m.handleAgentSpinnerTick(msg)

	case spotlightResultsMsg:
		return m.handleSpotlightResults(msg)

	case dirSizeMsg:
		return m.handleDirSizeMsg(msg)

	case openWithLoadedMsg:
		return m.handleOpenWithLoaded(msg)

	case volumeOpDoneMsg:
		return m.handleVolumeOpDone(msg)

	case emptyTrashDoneMsg:
		return m.handleEmptyTrashDone(msg)

	case systemClipboardLoadedMsg:
		return m.handleSystemClipboardLoaded(msg)

	case dragOutDoneMsg:
		return m.handleDragOutDone(msg)

	case previewThumbLoadedMsg:
		return m.handlePreviewThumbLoaded(msg)

	case folderSizesDoneMsg:
		return m.handleFolderSizesDone(msg)

	case diskUsageScanDoneMsg:
		return m.handleDiskUsageScanDone(msg)

	case dirChangedMsg:
		return m.handleDirChanged(msg)

	case tea.MouseMsg:
		return withPreviewThumb(m.handleMouse(msg))

	case tea.KeyMsg:
		if m.view == viewSettings {
			return withPreviewThumb(m.updateSettings(msg))
		}
		if m.view == viewSearch {
			return withPreviewThumb(m.updateSearch(msg))
		}
		if m.view == viewInspector {
			return withPreviewThumb(m.updateInspector(msg))
		}
		if m.view == viewOpenWith {
			return withPreviewThumb(m.updateOpenWith(msg))
		}
		if m.view == viewDiskUsage {
			return withPreviewThumb(m.updateDiskUsage(msg))
		}
		if m.view == viewPalette {
			return withPreviewThumb(m.updatePalette(msg))
		}
		if m.promptKind != promptNone {
			return withPreviewThumb(m.updatePrompt(msg))
		}
		if m.agentPane.open && m.agentPane.focused {
			return withPreviewThumb(m.updateAgentPane(msg))
		}
		if m.sidebarFocused {
			return withPreviewThumb(m.updateSidebar(msg))
		}
		m.statusMsg = ""
		return withPreviewThumb(m.updateBrowse(msg))
	}
	return m, nil
}

func (m Model) updateBrowse(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Shared keys across both Hint Mode and Cursor Mode
	switch key {
	case "ctrl+c", "q":
		m.cancelAgentRun()
		m.closeWatcher()
		return m, tea.Quit
	case "esc":
		if m.filterQuery != "" {
			m.filterQuery = ""
			m.applyFilter()
			return m, nil
		}
		if m.agentPane.open {
			m.closeAgentPane()
			return m, nil
		}
		m.cancelAgentRun()
		m.closeWatcher()
		return m, tea.Quit
	case "ctrl+f":
		m.openPrompt(promptFilter, m.filterQuery, len([]rune(m.filterQuery)), Entry{})
		return m, nil
	case "ctrl+p":
		m.openSearch(searchFuzzy)
		return m, nil
	case "ctrl+g":
		m.openSearch(searchGrep)
		return m, nil
	case "ctrl+s", "alt+s":
		m.openSearch(searchSpotlight)
		return m, nil
	case "ctrl+d":
		return m, m.openDiskUsageView(m.currentDir)
	case "alt+d":
		m.duplicateTargets()
		return m, nil
	case "ctrl+v":
		return m.startSystemClipboardPaste(false)
	case "ctrl+x":
		return m.startDragOut()
	case "tab":
		if m.mode == modeHint {
			m.mode = modeCursor
			start, end := m.pageBounds()
			if m.cursor < start || m.cursor >= end {
				m.cursor = start
			}
		} else {
			m.mode = modeHint
		}
		return m, nil
	case "[", "pgup":
		m.prevPage()
		return m, nil
	case "]", "pgdown":
		m.nextPage()
		return m, nil
	case "o":
		m.cycleSortField()
		return m, nil
	case "r":
		m.sortDesc = !m.sortDesc
		m.applySort()
		return m, nil
	case "t":
		m.foldersFirst = !m.foldersFirst
		m.applySort()
		return m, nil
	case "i":
		m.iconMode = m.iconMode.Next()
		return m, nil
	case "P":
		m.previewPane = !m.previewPane
		return m, nil
	case "I":
		return m, m.openInspector()
	case "w":
		if entry, ok := m.activePreviewEntry(); ok {
			m.triggerQuickLook(entry.Path)
		}
		return m, nil
	case "F":
		m.showSidebar = !m.showSidebar
		if !m.showSidebar {
			m.sidebarFocused = false
		} else {
			m.refreshSidebarPlaces()
		}
		return m, nil
	case "ctrl+b":
		if !m.showSidebar {
			m.showSidebar = true
			m.refreshSidebarPlaces()
			m.sidebarFocused = true
		} else {
			m.sidebarFocused = !m.sidebarFocused
		}
		return m, nil
	case "ctrl+t":
		m.newTab()
		return m, nil
	case "ctrl+w":
		m.closeActiveTab()
		return m, nil
	case "{":
		m.switchTab(-1)
		return m, nil
	case "}":
		m.switchTab(1)
		return m, nil
	case "|":
		m.toggleDualPane()
		return m, nil
	case "O":
		if entry, ok := m.activePreviewEntry(); ok {
			fn := m.openFn
			if fn == nil {
				fn = OpenWithDefaultApp
			}
			if err := fn(entry.Path); err != nil {
				m.errMsg = fmt.Sprintf("Open failed: %v", err)
			} else {
				m.statusMsg = fmt.Sprintf("Opened %q", entry.Name)
			}
		}
		return m, nil
	case "A", "ctrl+o":
		targets := m.targetEntries()
		if len(targets) == 0 {
			if entry, ok := m.activePreviewEntry(); ok {
				targets = []Entry{entry}
			}
		}
		return m, m.openOpenWithPicker(targets)
	case "E":
		target := m.currentDir
		if entry, ok := m.activePreviewEntry(); ok {
			target = entry.Path
		}
		fn := m.revealFn
		if fn == nil {
			fn = RevealInFinder
		}
		if err := fn(target); err != nil {
			m.errMsg = fmt.Sprintf("Reveal failed: %v", err)
		} else {
			m.statusMsg = fmt.Sprintf("Revealed %q in Finder", filepath.Base(target))
		}
		return m, nil
	case "C":
		target := m.currentDir
		if entry, ok := m.activePreviewEntry(); ok {
			target = entry.Path
		}
		fn := m.copyPathFn
		if fn == nil {
			fn = CopyPathToClipboard
		}
		if err := fn(target); err != nil {
			m.errMsg = fmt.Sprintf("Copy path failed: %v", err)
		} else {
			m.statusMsg = fmt.Sprintf("Copied path: %s", shortenHomePath(target))
		}
		return m, nil
	case "W":
		if entry, ok := m.activePreviewEntry(); ok {
			fn := m.copyFileFn
			if fn == nil {
				fn = CopyFileToPasteboard
			}
			if err := fn(entry.Path); err != nil {
				m.errMsg = fmt.Sprintf("Copy file failed: %v", err)
			} else {
				m.statusMsg = fmt.Sprintf("Copied %q to macOS pasteboard", entry.Name)
			}
		}
		return m, nil
	case "M":
		if entry, ok := m.activePreviewEntry(); ok {
			if IsDiskImage(entry.Path) {
				return m.startMountDiskImage(entry.Path)
			}
			if _, isVol := VolumeRootForPath(entry.Path); isVol {
				return m.startEjectVolume(entry.Path)
			}
		}
		if _, isVol := VolumeRootForPath(m.currentDir); isVol {
			return m.startEjectVolume(m.currentDir)
		}
		m.statusMsg = "Select a .dmg/.iso to mount or a /Volumes drive to eject"
		return m, nil
	case "U":
		if entry, ok := m.activePreviewEntry(); ok {
			if _, isVol := VolumeRootForPath(entry.Path); isVol {
				return m.startEjectVolume(entry.Path)
			}
		}
		if _, isVol := VolumeRootForPath(m.currentDir); isVol {
			return m.startEjectVolume(m.currentDir)
		}
		m.statusMsg = "No ejectable volume selected"
		return m, nil
	case "T":
		if m.isInTrash() {
			m.openEmptyTrashPrompt()
			return m, nil
		}
		td := m.activeTrashDir()
		if td == "" {
			m.errMsg = "Trash directory is unavailable"
			return m, nil
		}
		m.navigateTo(td)
		return m, nil
	case "R":
		if m.isInTrash() {
			targets := m.targetEntries()
			if len(targets) == 0 {
				if entry, ok := m.activePreviewEntry(); ok {
					targets = []Entry{entry}
				}
			}
			m.putBackTargets(targets)
		}
		return m, nil
	case "~":
		m.goHome()
		return m, nil
	case "-":
		m.goPrevDir()
		return m, nil
	case "<", "alt+left":
		m.goBack()
		return m, nil
	case ">", "alt+right":
		m.goForward()
		return m, nil
	case "@":
		m.openAndFocusAgentPane()
		return m, nil
	case ":", "ctrl+k":
		m.openCommandPalette()
		return m, nil
	case "?":
		m.view = viewSettings
		m.settingsCursor = 0
		m.settingsStatus = ""
		m.settingsErr = ""
		return m, nil
	}

	if m.mode == modeCursor {
		return m.updateCursorMode(key)
	}
	return m.updateHintMode(key)
}

func (m Model) updateHintMode(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "e":
		if parent := m.activeFS().Parent(m.currentDir); parent != m.currentDir {
			m.navigateTo(parent)
		}
		return m, nil
	case "y":
		m.showHidden = !m.showHidden
		m.reloadDir()
		return m, nil
	case " ":
		if entry, ok := m.activePreviewEntry(); ok {
			m.triggerQuickLook(entry.Path)
		}
		return m, nil
	case "up":
		m.mode = modeCursor
		start, _ := m.pageBounds()
		m.cursor = start
		m.moveCursor(-1)
		return m, nil
	case "down":
		m.mode = modeCursor
		start, _ := m.pageBounds()
		m.cursor = start
		return m, nil
	}

	if idx := strings.Index(hintKeys, key); idx >= 0 && len(key) == 1 {
		start, end := m.pageBounds()
		target := start + idx
		if target < end {
			if m.openEntry(target) {
				return m, tea.Quit
			}
			return m, nil
		}
		// When '/' is not mapped to a 20th entry on the current page, open live filter.
		if key == "/" {
			m.openPrompt(promptFilter, m.filterQuery, len([]rune(m.filterQuery)), Entry{})
			return m, nil
		}
	}

	return m, nil
}

func (m Model) updateCursorMode(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(1)
	case "g", "home":
		if len(m.entries) > 0 {
			m.cursor = 0
			m.page = 0
		}
	case "G", "end":
		if len(m.entries) > 0 {
			m.cursor = len(m.entries) - 1
			m.page = m.cursor / m.pageSize()
		}
	case "enter", "l", "right":
		if m.openEntry(m.cursor) {
			return m, tea.Quit
		}
	case "h", "left", "backspace", "e":
		if parent := m.activeFS().Parent(m.currentDir); parent != m.currentDir {
			m.navigateTo(parent)
		}
	case "y", ".":
		m.showHidden = !m.showHidden
		m.reloadDir()
	case "n":
		m.openPrompt(promptNewFile, "", 0, Entry{})
	case "N":
		m.openPrompt(promptNewDir, "", 0, Entry{})
	case "c", "f2":
		if m.cursor >= 0 && m.cursor < len(m.entries) {
			entry := m.entries[m.cursor]
			m.openPrompt(promptRename, entry.Name, RenameStemLen(entry.Name, entry.IsDir), entry)
		}
	case "B":
		return m.startBulkRename()
	case "d", "delete":
		targets := m.targetEntries()
		if len(targets) > 0 {
			if m.isInTrash() {
				m.openPrompt(promptConfirmDeletePermanent, "", 0, targets[0])
			} else {
				m.openPrompt(promptConfirmTrash, "", 0, targets[0])
			}
			m.promptTargets = targets
		}
	case " ":
		m.toggleMarkCurrent()
	case "V":
		m.toggleMarkAll()
	case "Y":
		m.yankTargets(clipCopy)
	case "x":
		m.yankTargets(clipCut)
	case "X":
		if len(m.clipboardPaths) > 0 {
			m.clipboardMode = clipNone
			m.clipboardPaths = nil
			m.statusMsg = "Cleared clipboard"
		}
	case "p":
		if m.clipboardMode == clipNone || len(m.clipboardPaths) == 0 {
			return m.startSystemClipboardPaste(true)
		}
		m.startPaste()
	case "z":
		targets := m.targetEntries()
		if len(targets) > 0 {
			defaultName := targets[0].Name + ".zip"
			if len(targets) > 1 {
				defaultName = "archive.zip"
			}
			m.openPrompt(promptCompress, defaultName, RenameStemLen(defaultName, false), targets[0])
			m.promptTargets = targets
		}
	case "Z":
		if m.cursor >= 0 && m.cursor < len(m.entries) {
			entry := m.entries[m.cursor]
			if !IsSupportedArchive(entry.Name) {
				m.errMsg = fmt.Sprintf("%q is not a .zip or .tar.gz archive", entry.Name)
			} else {
				count, err := ExtractArchive(entry.Path, m.currentDir)
				if err != nil {
					m.errMsg = fmt.Sprintf("Extract failed: %v", err)
				} else {
					m.reloadDir()
					m.statusMsg = fmt.Sprintf("Extracted %d file(s) from %q", count, entry.Name)
				}
			}
		}
	case "/":
		m.openPrompt(promptFilter, m.filterQuery, len([]rune(m.filterQuery)), Entry{})
	case "S":
		m.openSearch(searchSpotlight)
	case "m":
		m.toggleBookmarkCurrentDir()
	case "D":
		if m.cursor >= 0 && m.cursor < len(m.entries) {
			entry := m.entries[m.cursor]
			fn := m.cloudDownloadFn
			if fn == nil {
				fn = DownloadCloudFile
			}
			if err := fn(entry.Path); err != nil {
				m.errMsg = fmt.Sprintf("Cloud download failed: %v", err)
			} else {
				m.reloadDir()
				m.statusMsg = fmt.Sprintf("Triggered download for %q", entry.Name)
			}
		}
	case "K":
		if m.cursor >= 0 && m.cursor < len(m.entries) {
			entry := m.entries[m.cursor]
			fn := m.cloudEvictFn
			if fn == nil {
				fn = EvictCloudFile
			}
			if err := fn(entry.Path); err != nil {
				m.errMsg = fmt.Sprintf("Cloud evict failed: %v", err)
			} else {
				m.reloadDir()
				m.statusMsg = fmt.Sprintf("Evicted local copy of %q", entry.Name)
			}
		}
	case "u":
		m.performUndo()
	case "s":
		return m, m.startFolderSizesCalc()
	case "=", "+":
		m.duplicateTargets()
	}
	return m, nil
}

func (m Model) View() string {
	var frame string
	switch m.view {
	case viewSettings:
		frame = m.renderSettingsView()
	case viewSearch:
		frame = m.renderSearchView()
	case viewInspector:
		frame = m.renderInspectorView()
	case viewOpenWith:
		frame = m.renderOpenWithView()
	case viewDiskUsage:
		frame = m.renderDiskUsageView()
	case viewPalette:
		frame = m.renderPaletteView()
	default:
		frame = m.renderBrowseView()
	}

	if m.width <= 0 || m.height <= 0 {
		if m.previewThumb.clearKitty {
			return KittyClearSequence() + frame
		}
		return frame
	}
	placed := lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, frame)
	if m.previewThumb.clearKitty {
		return KittyClearSequence() + placed
	}
	return placed
}

func (m Model) renderBrowseView() string {
	fw := m.frameWidth()

	headerZone := m.renderHeader(fw)
	tabBarZone := m.renderTabBar(fw)
	locationZone := m.renderLocationCard(fw)

	contentW := fw
	sidebarW := 0
	if m.showSidebar && fw >= 64 {
		sidebarW = 22
		contentW = fw - sidebarW - 2
	}

	var mainContent string
	switch {
	case m.agentPane.open:
		mainContent = m.renderAgentSplitBody(contentW)
	case m.dualPane && len(m.tabs) >= 2:
		mainContent = m.renderDualPaneBody(contentW)
	case m.previewPane:
		mainContent = m.renderMillerBody(contentW)
	default:
		mainContent = m.renderEntries(contentW)
	}

	bodyZone := mainContent
	if sidebarW > 0 {
		paneH := m.maxEntryLines()
		if paneH > 23 {
			paneH = 23
		}
		if paneH < 10 {
			paneH = 10
		}
		sidebar := m.renderSidebarPane(sidebarW, paneH)
		bodyZone = lipgloss.JoinHorizontal(lipgloss.Top, sidebar, "  ", mainContent)
	}

	dividerZone := renderDivider(m.styles.Divider, fw)
	statusZone := m.renderStatusLine(fw)
	footerZone := m.renderFooter(fw)

	parts := []string{headerZone}
	if tabBarZone != "" {
		parts = append(parts, tabBarZone)
	}
	parts = append(parts,
		locationZone,
		"",
		bodyZone,
		"",
		dividerZone,
	)
	if statusZone != "" {
		parts = append(parts, statusZone)
	}
	parts = append(parts, footerZone)

	assembled := lipgloss.JoinVertical(lipgloss.Left, parts...)
	return renderFrame(m.styles.Renderer, fw, assembled)
}

func (m Model) sortLabel() string {
	arrow := "↑"
	if m.sortDesc {
		arrow = "↓"
	}
	return fmt.Sprintf("%s %s", m.sortField.Label(), arrow)
}

func (m Model) renderHeader(frameWidth int) string {
	dirCount, fileCount := 0, 0
	for _, e := range m.entries {
		if e.IsDir {
			dirCount++
		} else {
			fileCount++
		}
	}

	summary := fmt.Sprintf("  ·  %d items (%d dirs, %d files)", len(m.entries), dirCount, fileCount)
	left := m.styles.AppTitle.Render("hummingbird") + m.styles.Muted.Render(summary)

	var pills []string
	pills = append(pills, m.styles.SortPill.Render(m.sortLabel()))
	if m.totalPages() > 1 {
		pills = append(pills, m.styles.PagePill.Render(fmt.Sprintf("Page %d/%d", m.page+1, m.totalPages())))
	}
	if m.mode == modeCursor {
		pills = append(pills, m.styles.CursorPill.Render("CURSOR"))
	} else {
		pills = append(pills, m.styles.ModePill.Render("HINT"))
	}
	if IsRemotePath(m.currentDir) {
		pills = append(pills, m.styles.PagePill.Render("REMOTE"))
	}
	if m.isInTrash() {
		pills = append(pills, m.styles.WarnPill.Render("TRASH"))
	}
	if m.dualPane {
		pills = append(pills, m.styles.PagePill.Render("DUAL"))
	}
	if m.showSidebar {
		pills = append(pills, m.styles.PagePill.Render("PLACES"))
	}
	if m.previewPane {
		pills = append(pills, m.styles.PagePill.Render("PREVIEW"))
	}
	if m.agentPane.running {
		pills = append(pills, m.styles.ActivePill.Render("AGENT ●"))
	} else if m.agentPane.open {
		pills = append(pills, m.styles.PagePill.Render("AGENT"))
	}
	if m.filterQuery != "" {
		pills = append(pills, m.styles.ActivePill.Render("FILTER: "+truncateToWidth(m.filterQuery, 12)))
	}
	if m.showHidden {
		pills = append(pills, m.styles.WarnPill.Render("HIDDEN"))
	}
	if len(m.marked) > 0 {
		pills = append(pills, m.styles.WarnPill.Render(fmt.Sprintf("%d MARKED", len(m.marked))))
	}
	if len(m.clipboardPaths) > 0 {
		if m.clipboardMode == clipCut {
			pills = append(pills, m.styles.WarnPill.Render(fmt.Sprintf("CUT %d", len(m.clipboardPaths))))
		} else {
			pills = append(pills, m.styles.PagePill.Render(fmt.Sprintf("COPY %d", len(m.clipboardPaths))))
		}
	}
	right := strings.Join(pills, " ")

	return renderSplitLine(left, right, frameWidth)
}

func (m Model) renderLocationCard(frameWidth int) string {
	boxInnerWidth := frameWidth - 2
	if boxInnerWidth < 16 {
		boxInnerWidth = 16
	}
	textWidth := boxInnerWidth - 4
	if textWidth < 8 {
		textWidth = 8
	}

	rawPath := m.currentDir
	if !IsRemotePath(rawPath) {
		rawPath = shortenHomePath(rawPath)
	}

	freeRight := ""
	pathWidth := textWidth
	if m.volFreeBytes > 0 && !IsRemotePath(m.currentDir) && textWidth >= 28 {
		freeText := FormatSize(int64(m.volFreeBytes), false) + " free"
		freeRight = m.styles.Muted.Render(freeText)
		pathWidth = textWidth - lipgloss.Width(freeRight) - 2
		if pathWidth < 8 {
			pathWidth = 8
			freeRight = ""
		}
	}

	displayPath := truncatePathLeft(rawPath, pathWidth)
	styledPath := m.styleBreadcrumb(displayPath)
	content := styledPath
	if freeRight != "" {
		content = renderSplitLine(styledPath, freeRight, textWidth)
	}

	return m.styles.LocationBox.Width(boxInnerWidth).Render(content)
}

func (m Model) styleBreadcrumb(path string) string {
	idx := strings.LastIndex(path, "/")
	if idx < 0 || idx == len(path)-1 {
		return m.styles.PathCurrent.Render(path)
	}
	parent := path[:idx+1]
	current := path[idx+1:]
	return m.styles.PathParent.Render(parent) + m.styles.PathCurrent.Render(current)
}

func (m Model) renderEntries(frameWidth int) string {
	if len(m.entries) == 0 {
		if m.errMsg != "" {
			return "  " + m.styles.Muted.Render("(unable to read directory)")
		}
		return "  " + m.styles.Empty.Render("(empty directory)")
	}

	start, end := m.pageBounds()
	pageEntries := m.entries[start:end]
	now := time.Now()

	// Show right-aligned size (7 cols) + modified time (6 cols) when frame is wide enough.
	showMeta := frameWidth >= 52
	metaReserve := 0
	if showMeta {
		metaReserve = 17 // 2 gap + 7 size + 2 gap + 6 time
	}

	prefixWidth := 2
	if m.showHints {
		prefixWidth = 6
	}
	iconReserve := 0
	if m.iconMode != iconsNone {
		iconReserve = 2
	}

	maxNameWidth := frameWidth - prefixWidth - iconReserve - metaReserve
	if maxNameWidth < 10 {
		maxNameWidth = 10
	}

	var rows []string
	for i, entry := range pageEntries {
		if i > 0 && i%5 == 0 {
			rows = append(rows, "")
		}

		absIdx := start + i
		isSelected := m.mode == modeCursor && absIdx == m.cursor
		isMarked := m.marked[entry.Path]

		lead := "  "
		switch {
		case isSelected && isMarked:
			lead = m.styles.CursorMarker.Render("▸") + m.styles.MarkBadge.Render("●")
		case isSelected:
			lead = m.styles.CursorMarker.Render("▸") + " "
		case isMarked:
			lead = m.styles.MarkBadge.Render("●") + " "
		}

		iconPrefix := ""
		if icon := entry.Icon(m.iconMode); icon != "" {
			iconPrefix = m.styleEntry(entry, icon) + " "
		}

		name := truncateToWidth(entry.DisplayName(), maxNameWidth)
		styledName := m.styleEntry(entry, name)

		gitSuffix := ""
		if badge := m.gitStatus[entry.Name]; badge != "" {
			gitSuffix = " " + m.styleGitBadge(badge)
		}

		var left string
		if m.showHints {
			badge := "    "
			if i < len(hintKeys) {
				badgeStr := string(hintKeys[i]) + ")"
				if m.mode == modeCursor {
					badge = m.styles.Muted.Render(badgeStr) + "  "
				} else {
					badge = m.styles.KeyBadge.Render(badgeStr) + "  "
				}
			}
			left = lead + badge + iconPrefix + styledName + gitSuffix
		} else {
			left = lead + iconPrefix + styledName + gitSuffix
		}

		row := left
		if showMeta {
			var sizeVal string
			if entry.IsDir {
				if sz, ok := m.folderSizes[filepath.Clean(entry.Path)]; ok {
					sizeVal = FormatSize(sz, false)
				} else if m.folderSizesLoading {
					sizeVal = "…"
				} else {
					sizeVal = FormatSize(entry.Size, true)
				}
			} else {
				sizeVal = FormatSize(entry.Size, false)
			}
			sizeStr := fmt.Sprintf("%7s", sizeVal)
			timeStr := fmt.Sprintf("%6s", FormatRelativeTime(entry.ModTime, now))
			meta := m.styles.Meta.Render(sizeStr + "  " + timeStr)
			row = renderSplitLine(left, meta, frameWidth)
		}

		if isSelected {
			row = m.styles.CursorRow.Width(frameWidth).Render(row)
		}
		rows = append(rows, row)
	}

	return strings.Join(rows, "\n")
}

func (m Model) styleGitBadge(badge string) string {
	switch badge {
	case "A":
		return m.styles.GitAdd.Render(badge)
	case "?":
		return m.styles.GitUntracked.Render(badge)
	case "D", "!":
		return m.styles.GitDel.Render(badge)
	default:
		return m.styles.GitMod.Render(badge)
	}
}

func (m Model) styleEntry(entry Entry, name string) string {
	switch {
	case entry.IsCloudOnly:
		return m.styles.CloudOnly.Render(name)
	case entry.IsBrokenSymlink:
		return m.styles.SymlinkBroken.Render(name)
	case entry.IsDir && entry.IsSymlink:
		return m.styles.SymlinkDir.Render(name)
	case entry.IsSymlink:
		return m.styles.SymlinkFile.Render(name)
	case entry.IsDir && entry.IsHidden:
		return m.styles.HiddenDir.Render(name)
	case entry.IsDir:
		return m.styles.Dir.Render(name)
	case entry.IsHidden:
		return m.styles.HiddenFile.Render(name)
	case entry.IsExecutable:
		return m.styles.Executable.Render(name)
	default:
		return m.styles.File.Render(name)
	}
}

func (m Model) renderStatusLine(frameWidth int) string {
	if m.promptKind != promptNone {
		return m.renderPromptLine(frameWidth)
	}
	if m.errMsg != "" {
		return m.styles.Error.Render(truncateToWidth(m.errMsg, frameWidth))
	}
	if m.statusMsg != "" {
		return m.styles.ActivePill.Render("✓") + " " + m.styles.Muted.Render(truncateToWidth(m.statusMsg, frameWidth-4))
	}
	if len(m.clipboardPaths) > 0 {
		tag := "COPY"
		pillStyle := m.styles.PagePill
		if m.clipboardMode == clipCut {
			tag = "CUT"
			pillStyle = m.styles.WarnPill
		}
		names := make([]string, 0, len(m.clipboardPaths))
		for _, p := range m.clipboardPaths {
			names = append(names, filepath.Base(p))
		}
		prefix := pillStyle.Render(fmt.Sprintf("%s %d", tag, len(m.clipboardPaths))) + " "
		summary := strings.Join(names, ", ")
		avail := frameWidth - lipgloss.Width(prefix)
		if avail < 8 {
			avail = 8
		}
		return prefix + m.styles.Muted.Render(truncateToWidth(summary, avail))
	}
	if m.isInTrash() && m.mode == modeCursor && m.cursor >= 0 && m.cursor < len(m.entries) {
		if rec, ok := m.trashStore.Lookup(m.entries[m.cursor].Path); ok {
			prefix := m.styles.PagePill.Render("ORIGIN") + " "
			avail := frameWidth - lipgloss.Width(prefix)
			if avail < 8 {
				avail = 8
			}
			return prefix + m.styles.Muted.Render(truncatePathLeft(shortenHomePath(rec.OriginalPath), avail))
		}
	}
	return ""
}

func (m Model) renderFooter(frameWidth int) string {
	var parts []string
	if m.promptKind != promptNone {
		if m.promptKind == promptConfirmTrash {
			parts = []string{
				m.styles.FooterKey.Render("y/Enter)") + " Move to Trash",
				m.styles.FooterKey.Render("n/Esc)") + " Cancel",
			}
		} else if m.promptKind == promptConfirmEmptyTrash {
			parts = []string{
				m.styles.FooterKey.Render("y)") + " Empty Trash",
				m.styles.FooterKey.Render("n/Esc)") + " Cancel",
			}
		} else if m.promptKind == promptConfirmDeletePermanent {
			parts = []string{
				m.styles.FooterKey.Render("y)") + " Delete permanently",
				m.styles.FooterKey.Render("n/Esc)") + " Cancel",
			}
		} else if m.promptKind == promptConflict {
			parts = []string{
				m.styles.FooterKey.Render("o)") + " Overwrite",
				m.styles.FooterKey.Render("s)") + " Skip",
				m.styles.FooterKey.Render("r)") + " Rename",
				m.styles.FooterKey.Render("Esc)") + " Abort",
			}
		} else if m.promptKind == promptAgent {
			parts = []string{
				m.styles.FooterKey.Render("Enter)") + " Launch agy",
				m.styles.FooterKey.Render("Empty Enter)") + " Interactive",
				m.styles.FooterKey.Render("←/→)") + " Cursor",
				m.styles.FooterKey.Render("Esc)") + " Cancel",
			}
		} else if m.promptKind == promptRestoreDest {
			parts = []string{
				m.styles.FooterKey.Render("Enter)") + " Restore",
				m.styles.FooterKey.Render("←/→)") + " Cursor",
				m.styles.FooterKey.Render("Esc)") + " Cancel",
			}
		} else {
			parts = []string{
				m.styles.FooterKey.Render("Enter)") + " Confirm",
				m.styles.FooterKey.Render("←/→)") + " Cursor",
				m.styles.FooterKey.Render("Esc)") + " Cancel",
			}
		}
	} else if m.agentPane.open && m.agentPane.focused {
		parts = []string{
			m.styles.FooterKey.Render("Enter)") + " Send",
			m.styles.FooterKey.Render("Esc/Tab)") + " Files",
			m.styles.FooterKey.Render("↑/↓)") + " Scroll",
			m.styles.FooterKey.Render("^N)") + " New",
			m.styles.FooterKey.Render("^K)") + " Stop",
			m.styles.FooterKey.Render("^O)") + " Full agy",
		}
	} else if m.sidebarFocused {
		actionHint := m.styles.FooterKey.Render("E)") + " Eject volume"
		if m.sidebarCursor >= 0 && m.sidebarCursor < len(m.sidebarPlaces) && m.isTrashPlace(m.sidebarPlaces[m.sidebarCursor]) {
			actionHint = m.styles.FooterKey.Render("E)") + " Empty Trash"
		}
		parts = []string{
			m.styles.FooterKey.Render("Enter)") + " Open",
			actionHint,
			m.styles.FooterKey.Render("1-9)") + " Jump",
			m.styles.FooterKey.Render("Esc)") + " Back",
		}
	} else if m.isInTrash() && m.mode == modeCursor {
		parts = []string{
			m.styles.FooterKey.Render("Tab)") + " Hints",
			m.styles.FooterKey.Render("Space)") + " Mark",
			m.styles.FooterKey.Render("R)") + " Put Back",
			m.styles.FooterKey.Render("d)") + " Delete",
			m.styles.FooterKey.Render("T)") + " Empty Trash",
		}
		if m.totalPages() > 1 {
			parts = append(parts, m.styles.FooterKey.Render("[/])")+" Page")
		}
		parts = append(parts, m.styles.FooterKey.Render("q)")+" Quit")
	} else if m.mode == modeCursor {
		parts = []string{
			m.styles.FooterKey.Render("Tab)") + " Hints",
			m.styles.FooterKey.Render("Space)") + " Mark",
			m.styles.FooterKey.Render("Y/x/p)") + " Copy/Cut/Paste",
			m.styles.FooterKey.Render("n/c/d)") + " New/Ren/Trash",
			m.styles.FooterKey.Render("u)") + " Undo",
			m.styles.FooterKey.Render("@)") + " Agent",
		}
		if m.totalPages() > 1 {
			parts = append(parts, m.styles.FooterKey.Render("[/])")+" Page")
		}
		parts = append(parts, m.styles.FooterKey.Render("q)")+" Quit")
	} else if m.isInTrash() {
		parts = []string{
			m.styles.FooterKey.Render("Tab)") + " Cursor",
			m.styles.FooterKey.Render("R)") + " Put Back",
			m.styles.FooterKey.Render("T)") + " Empty Trash",
			m.styles.FooterKey.Render("e)") + " Parent",
			m.styles.FooterKey.Render("q)") + " Quit",
		}
	} else {
		parts = []string{
			m.styles.FooterKey.Render("Tab)") + " Cursor",
		}
		if m.totalPages() > 1 {
			parts = append(parts, m.styles.FooterKey.Render("[/])")+" Page")
		}
		parts = append(parts,
			m.styles.FooterKey.Render("e)")+" Parent",
			m.styles.FooterKey.Render("^F/)")+" Filter",
			m.styles.FooterKey.Render("^P/^G)")+" Find/Grep",
			m.styles.FooterKey.Render("@)")+" Agent",
			m.styles.FooterKey.Render(":)")+" Cmds",
			m.styles.FooterKey.Render("?)")+" Settings",
			m.styles.FooterKey.Render("q)")+" Quit",
		)
	}

	raw := strings.Join(parts, "  •  ")
	r := m.styles.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	return r.NewStyle().Width(frameWidth).Align(lipgloss.Left).Render(m.styles.Footer.Render(raw))
}

// openTTY opens /dev/tty so Bubble Tea renders to the user's terminal even when
// stdout is captured by the shell wrapper: hb_selection="$(command hummingbird)".
func openTTY() (*os.File, func()) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, func() {}
	}
	return tty, func() { _ = tty.Close() }
}

func main() {
	startDir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading current directory: %v\n", err)
		os.Exit(1)
	}

	tty, closeTTY := openTTY()
	defer closeTTY()

	opts := []tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion()}
	var renderer *lipgloss.Renderer
	if tty != nil {
		opts = append(opts, tea.WithInput(tty), tea.WithOutput(tty))
		renderer = lipgloss.NewRenderer(tty)
	} else {
		opts = append(opts, tea.WithOutput(os.Stderr))
		renderer = lipgloss.NewRenderer(os.Stderr)
	}

	cfgPath := DefaultConfigPath()
	cfg, cfgErr := LoadConfig(cfgPath)

	m := NewModelWithConfig(startDir, cfg, cfgPath, NewStyles(renderer))
	defer m.closeWatcher()
	if cfgErr != nil {
		m.errMsg = fmt.Sprintf("Config warning: %v", cfgErr)
	}
	p := tea.NewProgram(m, opts...)
	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error running hummingbird: %v\n", err)
		os.Exit(1)
	}

	if fm, ok := finalModel.(Model); ok {
		fmt.Print(fm.ResultPath())
	} else {
		fmt.Print(startDir)
	}
}
