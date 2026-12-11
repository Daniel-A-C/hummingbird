package main

import (
	"path/filepath"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fsnotify/fsnotify"
)

type dirChangedMsg struct {
	dir string
}

// DirWatcher wraps fsnotify to watch the active local directory and emit
// debounced dirChangedMsg notifications for Bubble Tea auto-refresh.
type DirWatcher struct {
	mu         sync.Mutex
	debounce   time.Duration
	fsw        *fsnotify.Watcher
	watchedDir string
	events     chan dirChangedMsg
	done       chan struct{}
	started    bool
	closed     bool
}

// NewDirWatcher creates a lazily-started directory watcher with the given debounce duration.
// No OS file descriptors are opened until Start is called.
func NewDirWatcher(debounce time.Duration) *DirWatcher {
	if debounce <= 0 {
		debounce = 150 * time.Millisecond
	}
	return &DirWatcher{
		debounce: debounce,
		events:   make(chan dirChangedMsg, 1),
		done:     make(chan struct{}),
	}
}

// Start initializes the underlying fsnotify watcher, begins watching dir (if local),
// and starts the debouncing event loop. Safe to call multiple times.
func (dw *DirWatcher) Start(dir string) error {
	if dw == nil {
		return nil
	}
	dw.mu.Lock()
	if dw.closed {
		dw.mu.Unlock()
		return nil
	}
	if !dw.started {
		fsw, err := fsnotify.NewWatcher()
		if err != nil {
			dw.mu.Unlock()
			return err
		}
		dw.fsw = fsw
		dw.started = true
		go dw.loop(fsw)
	}
	dw.mu.Unlock()

	return dw.Watch(dir)
}

// Watch switches the watched directory to dir (or pauses watching if dir is remote/empty).
// If Start has not been called yet, Watch is a no-op.
func (dw *DirWatcher) Watch(dir string) error {
	if dw == nil {
		return nil
	}
	dw.mu.Lock()
	defer dw.mu.Unlock()

	if !dw.started || dw.closed || dw.fsw == nil {
		return nil
	}

	nextDir := ""
	if dir != "" && !IsRemotePath(dir) {
		nextDir = filepath.Clean(dir)
	}
	if nextDir == dw.watchedDir {
		return nil
	}
	if dw.watchedDir != "" {
		_ = dw.fsw.Remove(dw.watchedDir)
		dw.watchedDir = ""
	}
	if nextDir == "" {
		return nil
	}
	if err := dw.fsw.Add(nextDir); err != nil {
		return err
	}
	dw.watchedDir = nextDir
	return nil
}

// Close shuts down the underlying fsnotify watcher and stops the background goroutine.
func (dw *DirWatcher) Close() {
	if dw == nil {
		return
	}
	dw.mu.Lock()
	if dw.closed {
		dw.mu.Unlock()
		return
	}
	dw.closed = true
	fsw := dw.fsw
	dw.fsw = nil
	close(dw.done)
	dw.mu.Unlock()

	if fsw != nil {
		_ = fsw.Close()
	}
}

func (dw *DirWatcher) loop(fsw *fsnotify.Watcher) {
	var timer *time.Timer
	var timerC <-chan time.Time

	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerC = nil
		}
	}
	defer stopTimer()

	for {
		select {
		case <-dw.done:
			return

		case _, ok := <-fsw.Events:
			if !ok {
				return
			}
			if timer == nil {
				timer = time.NewTimer(dw.debounce)
				timerC = timer.C
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(dw.debounce)
			}

		case _, ok := <-fsw.Errors:
			if !ok {
				return
			}

		case <-timerC:
			timer = nil
			timerC = nil

			dw.mu.Lock()
			dir := dw.watchedDir
			closed := dw.closed
			dw.mu.Unlock()
			if closed || dir == "" {
				continue
			}

			select {
			case dw.events <- dirChangedMsg{dir: dir}:
			default:
				// An unread notification is already queued.
			}
		}
	}
}

// WaitCmd returns a Bubble Tea command that blocks until the next debounced
// filesystem change event (or returns nil when closed).
func (dw *DirWatcher) WaitCmd() tea.Cmd {
	if dw == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case msg := <-dw.events:
			return msg
		case <-dw.done:
			return nil
		}
	}
}

func (m *Model) syncWatcher() {
	if m.watcher != nil {
		_ = m.watcher.Watch(m.currentDir)
	}
}

func (m *Model) closeWatcher() {
	if m.watcher != nil {
		m.watcher.Close()
	}
}

func (m Model) startWatcherCmd() tea.Cmd {
	if m.watcher == nil {
		return nil
	}
	w := m.watcher
	dir := m.currentDir
	return func() tea.Msg {
		if err := w.Start(dir); err != nil {
			return nil
		}
		select {
		case msg := <-w.events:
			return msg
		case <-w.done:
			return nil
		}
	}
}

func (m Model) handleDirChanged(msg dirChangedMsg) (tea.Model, tea.Cmd) {
	nextCmd := m.watcher.WaitCmd()
	if IsRemotePath(m.currentDir) || filepath.Clean(msg.dir) != filepath.Clean(m.currentDir) {
		return m, nextCmd
	}

	var selectedPath string
	if m.cursor >= 0 && m.cursor < len(m.entries) {
		selectedPath = m.entries[m.cursor].Path
	}

	m.reloadDir()
	if selectedPath != "" {
		m.selectEntryByPath(selectedPath)
	}
	m.refreshSidebarPlaces()
	return withPreviewThumb(m, nextCmd)
}
