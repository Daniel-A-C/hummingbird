package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// PaletteCommand describes an executable Hummingbird action and its keybinding metadata.
type PaletteCommand struct {
	ID       string
	Title    string
	Category string
	Shortcut string
	Keywords string
	Run      func(m *Model) tea.Cmd
}

type paletteState struct {
	all      []PaletteCommand
	filtered []PaletteCommand
	query    []rune
	pos      int
	cursor   int
	scroll   int
}

// BuildPaletteCommands returns the full registry of Hummingbird actions and keybindings.
func BuildPaletteCommands() []PaletteCommand {
	return []PaletteCommand{
		// Navigation
		{
			ID: "nav.parent", Title: "Go to Parent Directory", Category: "Navigate", Shortcut: "e / ←",
			Keywords: "up folder back dir",
			Run: func(m *Model) tea.Cmd {
				if parent := m.activeFS().Parent(m.currentDir); parent != m.currentDir {
					m.navigateTo(parent)
				}
				return nil
			},
		},
		{
			ID: "nav.home", Title: "Go to Home Directory", Category: "Navigate", Shortcut: "~",
			Keywords: "user root home",
			Run: func(m *Model) tea.Cmd {
				m.goHome()
				return nil
			},
		},
		{
			ID: "nav.prev", Title: "Go to Previous Directory", Category: "Navigate", Shortcut: "-",
			Keywords: "last toggle dir",
			Run: func(m *Model) tea.Cmd {
				m.goPrevDir()
				return nil
			},
		},
		{
			ID: "nav.back", Title: "History Back", Category: "Navigate", Shortcut: "< / Alt+←",
			Keywords: "undo navigate previous",
			Run: func(m *Model) tea.Cmd {
				m.goBack()
				return nil
			},
		},
		{
			ID: "nav.forward", Title: "History Forward", Category: "Navigate", Shortcut: "> / Alt+→",
			Keywords: "next navigate",
			Run: func(m *Model) tea.Cmd {
				m.goForward()
				return nil
			},
		},
		{
			ID: "nav.trash", Title: "Open Trash", Category: "Trash", Shortcut: "T",
			Keywords: "bin deleted restore browse",
			Run: func(m *Model) tea.Cmd {
				td := m.activeTrashDir()
				if td == "" {
					m.errMsg = "Trash directory is unavailable"
					return nil
				}
				m.navigateTo(td)
				return nil
			},
		},
		{
			ID: "nav.bookmark", Title: "Toggle Bookmark for Current Folder", Category: "Navigate", Shortcut: "m",
			Keywords: "favorite pin sidebar place",
			Run: func(m *Model) tea.Cmd {
				m.toggleBookmarkCurrentDir()
				return nil
			},
		},
		{
			ID: "tabs.new", Title: "New Tab", Category: "Tabs", Shortcut: "Ctrl+T",
			Keywords: "open split tab",
			Run: func(m *Model) tea.Cmd {
				m.newTab()
				return nil
			},
		},
		{
			ID: "tabs.close", Title: "Close Active Tab", Category: "Tabs", Shortcut: "Ctrl+W",
			Keywords: "remove tab",
			Run: func(m *Model) tea.Cmd {
				m.closeActiveTab()
				return nil
			},
		},
		{
			ID: "tabs.prev", Title: "Previous Tab", Category: "Tabs", Shortcut: "{",
			Keywords: "switch left tab",
			Run: func(m *Model) tea.Cmd {
				m.switchTab(-1)
				return nil
			},
		},
		{
			ID: "tabs.next", Title: "Next Tab", Category: "Tabs", Shortcut: "}",
			Keywords: "switch right tab",
			Run: func(m *Model) tea.Cmd {
				m.switchTab(1)
				return nil
			},
		},

		// Search & Filter
		{
			ID: "search.filter", Title: "Live Filter Current Folder", Category: "Search", Shortcut: "Ctrl+F / /",
			Keywords: "narrow match filter",
			Run: func(m *Model) tea.Cmd {
				m.openPrompt(promptFilter, m.filterQuery, len([]rune(m.filterQuery)), Entry{})
				return nil
			},
		},
		{
			ID: "search.fuzzy", Title: "Fuzzy Find Files", Category: "Search", Shortcut: "Ctrl+P",
			Keywords: "locate recursive search files",
			Run: func(m *Model) tea.Cmd {
				m.openSearch(searchFuzzy)
				return nil
			},
		},
		{
			ID: "search.grep", Title: "Grep File Contents", Category: "Search", Shortcut: "Ctrl+G",
			Keywords: "ripgrep text search inside",
			Run: func(m *Model) tea.Cmd {
				m.openSearch(searchGrep)
				return nil
			},
		},
		{
			ID: "search.spotlight", Title: "macOS Spotlight Search", Category: "Search", Shortcut: "Ctrl+S / S",
			Keywords: "mdfind macos global find",
			Run: func(m *Model) tea.Cmd {
				m.openSearch(searchSpotlight)
				return nil
			},
		},

		// Storage & Disk Usage
		{
			ID: "storage.disk_usage", Title: "Disk Usage Cleanup View", Category: "Storage", Shortcut: "Ctrl+D",
			Keywords: "ncdu space largest files folders clean size",
			Run: func(m *Model) tea.Cmd {
				return m.openDiskUsageView(m.currentDir)
			},
		},
		{
			ID: "storage.folder_sizes", Title: "Calculate Folder Sizes", Category: "Storage", Shortcut: "s",
			Keywords: "du directory size async",
			Run: func(m *Model) tea.Cmd {
				return m.startFolderSizesCalc()
			},
		},

		// File Operations
		{
			ID: "file.new", Title: "New File", Category: "File Ops", Shortcut: "n",
			Keywords: "create touch file",
			Run: func(m *Model) tea.Cmd {
				m.openPrompt(promptNewFile, "", 0, Entry{})
				return nil
			},
		},
		{
			ID: "file.new_dir", Title: "New Folder", Category: "File Ops", Shortcut: "N",
			Keywords: "create mkdir directory",
			Run: func(m *Model) tea.Cmd {
				m.openPrompt(promptNewDir, "", 0, Entry{})
				return nil
			},
		},
		{
			ID: "file.rename", Title: "Rename Selected Item", Category: "File Ops", Shortcut: "c / F2",
			Keywords: "mv move change name",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
					m.openPrompt(promptRename, entry.Name, RenameStemLen(entry.Name, entry.IsDir), entry)
				}
				return nil
			},
		},
		{
			ID: "file.bulk_rename", Title: "Bulk Rename in Editor", Category: "File Ops", Shortcut: "B",
			Keywords: "batch multi rename vim nvim",
			Run: func(m *Model) tea.Cmd {
				updated, cmd := m.startBulkRename()
				if um, ok := updated.(Model); ok {
					*m = um
				}
				return cmd
			},
		},
		{
			ID: "file.trash", Title: "Move Selected to Trash", Category: "File Ops", Shortcut: "d / Del",
			Keywords: "delete remove rm",
			Run: func(m *Model) tea.Cmd {
				targets := m.targetEntries()
				if len(targets) > 0 {
					if m.isInTrash() {
						m.openPrompt(promptConfirmDeletePermanent, "", 0, targets[0])
					} else {
						m.openPrompt(promptConfirmTrash, "", 0, targets[0])
					}
					m.promptTargets = targets
				}
				return nil
			},
		},
		{
			ID: "file.copy", Title: "Copy Selected to Clipboard", Category: "File Ops", Shortcut: "Y",
			Keywords: "yank copy",
			Run: func(m *Model) tea.Cmd {
				m.yankTargets(clipCopy)
				return nil
			},
		},
		{
			ID: "file.duplicate", Title: "Duplicate Selected Item(s) in Place", Category: "File Ops", Shortcut: "= / Alt+D",
			Keywords: "clone copy in place finder",
			Run: func(m *Model) tea.Cmd {
				m.duplicateTargets()
				return nil
			},
		},
		{
			ID: "file.cut", Title: "Cut Selected to Clipboard", Category: "File Ops", Shortcut: "x",
			Keywords: "move yank",
			Run: func(m *Model) tea.Cmd {
				m.yankTargets(clipCut)
				return nil
			},
		},
		{
			ID: "file.paste", Title: "Paste from Clipboard", Category: "File Ops", Shortcut: "p",
			Keywords: "copy move paste",
			Run: func(m *Model) tea.Cmd {
				if m.clipboardMode == clipNone || len(m.clipboardPaths) == 0 {
					updated, cmd := m.startSystemClipboardPaste(true)
					if um, ok := updated.(Model); ok {
						*m = um
					}
					return cmd
				}
				m.startPaste()
				return nil
			},
		},
		{
			ID: "file.clear_clip", Title: "Clear Internal Clipboard", Category: "File Ops", Shortcut: "X",
			Keywords: "reset yank cut copy",
			Run: func(m *Model) tea.Cmd {
				m.clipboardMode = clipNone
				m.clipboardPaths = nil
				m.statusMsg = "Cleared clipboard"
				return nil
			},
		},
		{
			ID: "file.compress", Title: "Compress to Archive (.zip / .tar.gz)", Category: "File Ops", Shortcut: "z",
			Keywords: "zip tar gzip pack",
			Run: func(m *Model) tea.Cmd {
				targets := m.targetEntries()
				if len(targets) > 0 {
					defaultName := targets[0].Name + ".zip"
					if len(targets) > 1 {
						defaultName = "archive.zip"
					}
					m.openPrompt(promptCompress, defaultName, RenameStemLen(defaultName, false), targets[0])
					m.promptTargets = targets
				}
				return nil
			},
		},
		{
			ID: "file.extract", Title: "Extract Archive", Category: "File Ops", Shortcut: "Z",
			Keywords: "unzip untar decompress",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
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
				return nil
			},
		},
		{
			ID: "file.mark_all", Title: "Toggle Mark All Items", Category: "File Ops", Shortcut: "V",
			Keywords: "select all multi",
			Run: func(m *Model) tea.Cmd {
				m.toggleMarkAll()
				return nil
			},
		},
		{
			ID: "file.undo", Title: "Undo Last File Operation", Category: "File Ops", Shortcut: "u",
			Keywords: "revert restore rename trash move",
			Run: func(m *Model) tea.Cmd {
				m.performUndo()
				return nil
			},
		},

		// Trash Actions
		{
			ID: "trash.put_back", Title: "Put Back Trashed Item(s)", Category: "Trash", Shortcut: "R",
			Keywords: "restore recover undelete",
			Run: func(m *Model) tea.Cmd {
				if !m.isInTrash() {
					m.statusMsg = "Open Trash (T) to Put Back trashed items"
					return nil
				}
				targets := m.targetEntries()
				if len(targets) == 0 {
					if entry, ok := m.activePreviewEntry(); ok {
						targets = []Entry{entry}
					}
				}
				m.putBackTargets(targets)
				return nil
			},
		},
		{
			ID: "trash.empty", Title: "Empty Trash", Category: "Trash", Shortcut: "T (in Trash)",
			Keywords: "purge clear delete permanently bin",
			Run: func(m *Model) tea.Cmd {
				m.openEmptyTrashPrompt()
				return nil
			},
		},

		// macOS & System
		{
			ID: "macos.open", Title: "Open with Default App", Category: "macOS", Shortcut: "O",
			Keywords: "launch run system",
			Run: func(m *Model) tea.Cmd {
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
				return nil
			},
		},
		{
			ID: "macos.open_with", Title: "Open With… App Picker", Category: "macOS", Shortcut: "A / Ctrl+O",
			Keywords: "application choose launch",
			Run: func(m *Model) tea.Cmd {
				targets := m.targetEntries()
				if len(targets) == 0 {
					if entry, ok := m.activePreviewEntry(); ok {
						targets = []Entry{entry}
					}
				}
				return m.openOpenWithPicker(targets)
			},
		},
		{
			ID: "macos.quicklook", Title: "Quick Look Preview", Category: "macOS", Shortcut: "w",
			Keywords: "qlmanage inspect preview",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
					m.triggerQuickLook(entry.Path)
				}
				return nil
			},
		},
		{
			ID: "macos.reveal", Title: "Reveal in Finder", Category: "macOS", Shortcut: "E",
			Keywords: "show finder window",
			Run: func(m *Model) tea.Cmd {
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
				return nil
			},
		},
		{
			ID: "macos.copy_path", Title: "Copy Path to Clipboard", Category: "macOS", Shortcut: "C",
			Keywords: "pbcopy path string",
			Run: func(m *Model) tea.Cmd {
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
				return nil
			},
		},
		{
			ID: "macos.copy_file", Title: "Copy File to macOS Pasteboard", Category: "macOS", Shortcut: "W",
			Keywords: "clipboard finder slack mail",
			Run: func(m *Model) tea.Cmd {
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
				return nil
			},
		},
		{
			ID: "macos.paste_system", Title: "Paste Files / Image from System Clipboard", Category: "macOS", Shortcut: "Ctrl+V",
			Keywords: "screenshot png finder pasteboard",
			Run: func(m *Model) tea.Cmd {
				updated, cmd := m.startSystemClipboardPaste(false)
				if um, ok := updated.(Model); ok {
					*m = um
				}
				return cmd
			},
		},
		{
			ID: "macos.drag_out", Title: "Drag & Drop Selected Files to GUI Apps", Category: "macOS", Shortcut: "Ctrl+X",
			Keywords: "dragon drag drop slack mail chrome figma share export",
			Run: func(m *Model) tea.Cmd {
				updated, cmd := m.startDragOut()
				if um, ok := updated.(Model); ok {
					*m = um
				}
				return cmd
			},
		},
		{
			ID: "macos.mount_eject", Title: "Mount Disk Image / Eject Volume", Category: "macOS", Shortcut: "M",
			Keywords: "dmg iso usb unmount detach",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
					if IsDiskImage(entry.Path) {
						updated, cmd := m.startMountDiskImage(entry.Path)
						if um, ok := updated.(Model); ok {
							*m = um
						}
						return cmd
					}
					if _, isVol := VolumeRootForPath(entry.Path); isVol {
						updated, cmd := m.startEjectVolume(entry.Path)
						if um, ok := updated.(Model); ok {
							*m = um
						}
						return cmd
					}
				}
				if _, isVol := VolumeRootForPath(m.currentDir); isVol {
					updated, cmd := m.startEjectVolume(m.currentDir)
					if um, ok := updated.(Model); ok {
						*m = um
					}
					return cmd
				}
				m.statusMsg = "Select a .dmg/.iso to mount or a /Volumes drive to eject"
				return nil
			},
		},
		{
			ID: "macos.eject", Title: "Eject Volume", Category: "macOS", Shortcut: "U",
			Keywords: "unmount detach usb dmg",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
					if _, isVol := VolumeRootForPath(entry.Path); isVol {
						updated, cmd := m.startEjectVolume(entry.Path)
						if um, ok := updated.(Model); ok {
							*m = um
						}
						return cmd
					}
				}
				if _, isVol := VolumeRootForPath(m.currentDir); isVol {
					updated, cmd := m.startEjectVolume(m.currentDir)
					if um, ok := updated.(Model); ok {
						*m = um
					}
					return cmd
				}
				m.statusMsg = "No ejectable volume selected"
				return nil
			},
		},
		{
			ID: "macos.inspector", Title: "Get Info / File Inspector", Category: "macOS", Shortcut: "I",
			Keywords: "metadata permissions tags size info",
			Run: func(m *Model) tea.Cmd {
				return m.openInspector()
			},
		},
		{
			ID: "cloud.download", Title: "Download Cloud File Locally", Category: "Cloud", Shortcut: "D",
			Keywords: "icloud brctl hydrate",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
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
				return nil
			},
		},
		{
			ID: "cloud.evict", Title: "Evict Local Cloud Copy", Category: "Cloud", Shortcut: "K",
			Keywords: "icloud brctl offload free space",
			Run: func(m *Model) tea.Cmd {
				if entry, ok := m.activePreviewEntry(); ok {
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
				return nil
			},
		},

		// View & Layout
		{
			ID: "view.mode", Title: "Toggle Hint / Cursor Mode", Category: "View", Shortcut: "Tab",
			Keywords: "navigation keys vim",
			Run: func(m *Model) tea.Cmd {
				if m.mode == modeHint {
					m.mode = modeCursor
					start, end := m.pageBounds()
					if m.cursor < start || m.cursor >= end {
						m.cursor = start
					}
				} else {
					m.mode = modeHint
				}
				return nil
			},
		},
		{
			ID: "view.preview", Title: "Toggle Preview Pane (Miller Columns)", Category: "View", Shortcut: "P",
			Keywords: "thumbnails image pdf code",
			Run: func(m *Model) tea.Cmd {
				m.previewPane = !m.previewPane
				return nil
			},
		},
		{
			ID: "view.sidebar", Title: "Toggle Places Sidebar", Category: "View", Shortcut: "F",
			Keywords: "favorites bookmarks volumes trash",
			Run: func(m *Model) tea.Cmd {
				m.showSidebar = !m.showSidebar
				if !m.showSidebar {
					m.sidebarFocused = false
				} else {
					m.refreshSidebarPlaces()
				}
				return nil
			},
		},
		{
			ID: "view.focus_sidebar", Title: "Focus Places Sidebar", Category: "View", Shortcut: "Ctrl+B",
			Keywords: "sidebar jump places",
			Run: func(m *Model) tea.Cmd {
				if !m.showSidebar {
					m.showSidebar = true
					m.refreshSidebarPlaces()
					m.sidebarFocused = true
				} else {
					m.sidebarFocused = !m.sidebarFocused
				}
				return nil
			},
		},
		{
			ID: "view.dual_pane", Title: "Toggle Dual-Pane View", Category: "View", Shortcut: "|",
			Keywords: "split two panes tabs",
			Run: func(m *Model) tea.Cmd {
				m.toggleDualPane()
				return nil
			},
		},
		{
			ID: "view.hidden", Title: "Toggle Hidden Files", Category: "View", Shortcut: "y / .",
			Keywords: "dotfiles show hide",
			Run: func(m *Model) tea.Cmd {
				m.showHidden = !m.showHidden
				m.reloadDir()
				return nil
			},
		},
		{
			ID: "view.sort", Title: "Cycle Sort Field (Name / Mod / Size / Kind)", Category: "View", Shortcut: "o",
			Keywords: "order sort",
			Run: func(m *Model) tea.Cmd {
				m.cycleSortField()
				return nil
			},
		},
		{
			ID: "view.sort_rev", Title: "Reverse Sort Order", Category: "View", Shortcut: "r",
			Keywords: "ascending descending flip",
			Run: func(m *Model) tea.Cmd {
				m.sortDesc = !m.sortDesc
				m.applySort()
				return nil
			},
		},
		{
			ID: "view.folders_first", Title: "Toggle Folders First", Category: "View", Shortcut: "t",
			Keywords: "directories sort top",
			Run: func(m *Model) tea.Cmd {
				m.foldersFirst = !m.foldersFirst
				m.applySort()
				return nil
			},
		},
		{
			ID: "view.icons", Title: "Cycle Icon Mode (Off / ASCII / Nerd)", Category: "View", Shortcut: "i",
			Keywords: "glyphs icons",
			Run: func(m *Model) tea.Cmd {
				m.iconMode = m.iconMode.Next()
				return nil
			},
		},
		{
			ID: "view.settings", Title: "Open Settings Menu", Category: "View", Shortcut: "?",
			Keywords: "preferences config toml",
			Run: func(m *Model) tea.Cmd {
				m.view = viewSettings
				m.settingsCursor = 0
				m.settingsStatus = ""
				m.settingsErr = ""
				return nil
			},
		},

		// Agent
		{
			ID: "agent.open", Title: "Open Antigravity Agent Pane", Category: "Agent", Shortcut: "@",
			Keywords: "ai chat assistant agy",
			Run: func(m *Model) tea.Cmd {
				m.openAndFocusAgentPane()
				return nil
			},
		},
	}
}

// FilterPaletteCommands fuzzy-filters commands by title, shortcut, category, and keywords.
func FilterPaletteCommands(commands []PaletteCommand, query string) []PaletteCommand {
	q := strings.TrimSpace(query)
	if q == "" {
		out := make([]PaletteCommand, len(commands))
		copy(out, commands)
		return out
	}

	type scored struct {
		cmd   PaletteCommand
		score int
		idx   int
	}
	var matches []scored

	for idx, cmd := range commands {
		best := -1 << 30
		matched := false

		if ok, s := FuzzyMatch(q, cmd.Title); ok {
			matched = true
			if s+40 > best {
				best = s + 40
			}
		}
		if ok, s := FuzzyMatch(q, cmd.Shortcut); ok {
			matched = true
			if s+20 > best {
				best = s + 20
			}
		}
		if ok, s := FuzzyMatch(q, cmd.Category); ok {
			matched = true
			if s+10 > best {
				best = s + 10
			}
		}
		if ok, s := FuzzyMatch(q, cmd.Title+" "+cmd.Category+" "+cmd.Shortcut+" "+cmd.Keywords); ok {
			matched = true
			if s > best {
				best = s
			}
		}
		if matched {
			matches = append(matches, scored{cmd: cmd, score: best, idx: idx})
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].idx < matches[j].idx
	})

	out := make([]PaletteCommand, len(matches))
	for i, m := range matches {
		out[i] = m.cmd
	}
	return out
}

func (m *Model) openCommandPalette() {
	all := BuildPaletteCommands()
	m.palette = paletteState{
		all:      all,
		filtered: all,
	}
	m.view = viewPalette
}

func (m *Model) refreshPaletteFilter() {
	m.palette.filtered = FilterPaletteCommands(m.palette.all, string(m.palette.query))
	m.palette.cursor = 0
	m.palette.scroll = 0
}

func (m *Model) clampPaletteCursor(visibleRows int) {
	n := len(m.palette.filtered)
	if n == 0 {
		m.palette.cursor = 0
		m.palette.scroll = 0
		return
	}
	if m.palette.cursor < 0 {
		m.palette.cursor = 0
	}
	if m.palette.cursor >= n {
		m.palette.cursor = n - 1
	}
	if visibleRows < 1 {
		visibleRows = 12
	}
	if m.palette.cursor < m.palette.scroll {
		m.palette.scroll = m.palette.cursor
	}
	if m.palette.cursor >= m.palette.scroll+visibleRows {
		m.palette.scroll = m.palette.cursor - visibleRows + 1
	}
}

func (m Model) updatePalette(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	visibleRows := m.maxEntryLines() - 2
	if visibleRows < 5 {
		visibleRows = 5
	}

	switch msg.Type {
	case tea.KeyCtrlC:
		m.closeWatcher()
		return m, tea.Quit
	case tea.KeyEsc:
		m.view = viewBrowse
		return m, nil
	case tea.KeyUp, tea.KeyCtrlP:
		if m.palette.cursor > 0 {
			m.palette.cursor--
			m.clampPaletteCursor(visibleRows)
		}
		return m, nil
	case tea.KeyDown, tea.KeyCtrlN:
		if m.palette.cursor < len(m.palette.filtered)-1 {
			m.palette.cursor++
			m.clampPaletteCursor(visibleRows)
		}
		return m, nil
	case tea.KeyEnter:
		if m.palette.cursor >= 0 && m.palette.cursor < len(m.palette.filtered) {
			cmd := m.palette.filtered[m.palette.cursor]
			m.view = viewBrowse
			if cmd.Run != nil {
				return m, cmd.Run(&m)
			}
		} else {
			m.view = viewBrowse
		}
		return m, nil
	case tea.KeyLeft:
		if m.palette.pos > 0 {
			m.palette.pos--
		}
		return m, nil
	case tea.KeyRight:
		if m.palette.pos < len(m.palette.query) {
			m.palette.pos++
		}
		return m, nil
	case tea.KeyHome, tea.KeyCtrlA:
		m.palette.pos = 0
		return m, nil
	case tea.KeyEnd, tea.KeyCtrlE:
		m.palette.pos = len(m.palette.query)
		return m, nil
	case tea.KeyCtrlU:
		m.palette.query = m.palette.query[m.palette.pos:]
		m.palette.pos = 0
		m.refreshPaletteFilter()
		return m, nil
	case tea.KeyBackspace:
		if m.palette.pos > 0 {
			m.palette.query = append(m.palette.query[:m.palette.pos-1], m.palette.query[m.palette.pos:]...)
			m.palette.pos--
			m.refreshPaletteFilter()
		}
		return m, nil
	case tea.KeyDelete:
		if m.palette.pos < len(m.palette.query) {
			m.palette.query = append(m.palette.query[:m.palette.pos], m.palette.query[m.palette.pos+1:]...)
			m.refreshPaletteFilter()
		}
		return m, nil
	case tea.KeySpace:
		m.insertPaletteRunes([]rune{' '})
		return m, nil
	case tea.KeyRunes:
		m.insertPaletteRunes(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m *Model) insertPaletteRunes(rs []rune) {
	if len(rs) == 0 {
		return
	}
	updated := make([]rune, 0, len(m.palette.query)+len(rs))
	updated = append(updated, m.palette.query[:m.palette.pos]...)
	updated = append(updated, rs...)
	updated = append(updated, m.palette.query[m.palette.pos:]...)
	m.palette.query = updated
	m.palette.pos += len(rs)
	m.refreshPaletteFilter()
}

func (m Model) renderPaletteView() string {
	fw := m.frameWidth()
	p := m.palette

	countLabel := fmt.Sprintf("%d/%d", len(p.filtered), len(p.all))
	header := renderSplitLine(
		m.styles.AppTitle.Render("hummingbird")+m.styles.Muted.Render("  ·  Command Palette & Keys"),
		m.styles.ModePill.Render("COMMANDS")+" "+m.styles.PagePill.Render(countLabel),
		fw,
	)

	boxInnerW := fw - 2
	if boxInnerW < 16 {
		boxInnerW = 16
	}
	before := string(p.query[:p.pos])
	after := string(p.query[p.pos:])
	cursor := m.styles.CursorMarker.Render("▏")
	var inputLine string
	if len(p.query) == 0 {
		placeholder := truncateToWidth("Type a command, category, or keybinding…", boxInnerW-8)
		inputLine = m.styles.KeyBadge.Render("> ") + cursor + m.styles.Muted.Render(placeholder)
	} else {
		inputLine = m.styles.KeyBadge.Render("> ") + m.styles.File.Render(before) + cursor + m.styles.File.Render(after)
	}
	inputBox := m.styles.LocationBox.Width(boxInnerW).Render(inputLine)

	visibleRows := m.maxEntryLines() - 2
	if visibleRows < 5 {
		visibleRows = 5
	}

	var body string
	if len(p.filtered) == 0 {
		body = "  " + m.styles.Empty.Render("(no matching commands)")
	} else {
		end := p.scroll + visibleRows
		if end > len(p.filtered) {
			end = len(p.filtered)
		}
		rows := make([]string, 0, end-p.scroll)
		for i := p.scroll; i < end; i++ {
			cmd := p.filtered[i]
			isSel := i == p.cursor

			lead := "  "
			if isSel {
				lead = m.styles.CursorMarker.Render("▸") + " "
			}
			cat := m.styles.Muted.Render(fmt.Sprintf("%-9s", truncateToWidth(cmd.Category, 9)))
			shortcut := m.styles.KeyBadge.Render(cmd.Shortcut)
			shortcutW := lipgloss.Width(shortcut)

			titleMax := fw - 2 - 10 - shortcutW - 3
			if titleMax < 10 {
				titleMax = 10
			}
			title := m.styles.File.Render(truncateToWidth(cmd.Title, titleMax))
			left := lead + cat + " " + title
			row := renderSplitLine(left, shortcut, fw)
			if isSel {
				row = m.styles.CursorRow.Width(fw).Render(row)
			}
			rows = append(rows, row)
		}
		body = strings.Join(rows, "\n")
	}

	divider := renderDivider(m.styles.Divider, fw)
	footer := m.styles.Footer.Render(
		m.styles.FooterKey.Render("Enter)") + " Run  •  " +
			m.styles.FooterKey.Render("↑/↓)") + " Select  •  " +
			m.styles.FooterKey.Render("^U)") + " Clear  •  " +
			m.styles.FooterKey.Render("Esc)") + " Close",
	)

	assembled := lipgloss.JoinVertical(lipgloss.Left, header, inputBox, "", body, "", divider, footer)
	return renderFrame(m.styles.Renderer, fw, assembled)
}
