package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// TrashRecord stores the original path of a trashed item so Put Back works across sessions.
type TrashRecord struct {
	TrashPath    string    `json:"trash_path"`
	OriginalPath string    `json:"original_path"`
	TrashedAt    time.Time `json:"trashed_at"`
}

// TrashStore persists TrashRecord entries keyed by cleaned TrashPath.
type TrashStore struct {
	Records map[string]TrashRecord `json:"records"`
}

func NewTrashStore() *TrashStore {
	return &TrashStore{Records: make(map[string]TrashRecord)}
}

func (ts *TrashStore) Record(trashPath, originalPath string, now time.Time) {
	if ts == nil || trashPath == "" || originalPath == "" {
		return
	}
	if ts.Records == nil {
		ts.Records = make(map[string]TrashRecord)
	}
	cleanTrash := filepath.Clean(trashPath)
	cleanOrig := filepath.Clean(originalPath)
	ts.Records[cleanTrash] = TrashRecord{
		TrashPath:    cleanTrash,
		OriginalPath: cleanOrig,
		TrashedAt:    now.UTC(),
	}
}

func (ts *TrashStore) Lookup(trashPath string) (TrashRecord, bool) {
	if ts == nil || trashPath == "" || len(ts.Records) == 0 {
		return TrashRecord{}, false
	}
	rec, ok := ts.Records[filepath.Clean(trashPath)]
	return rec, ok
}

func (ts *TrashStore) Remove(trashPath string) {
	if ts == nil || trashPath == "" || len(ts.Records) == 0 {
		return
	}
	delete(ts.Records, filepath.Clean(trashPath))
}

// RemoveUnder removes all records whose TrashPath is inside dir (e.g. after emptying Trash).
func (ts *TrashStore) RemoveUnder(dir string) {
	if ts == nil || dir == "" || len(ts.Records) == 0 {
		return
	}
	for k := range ts.Records {
		if IsPathInsideDir(k, dir) {
			delete(ts.Records, k)
		}
	}
}

// Prune removes records whose TrashPath no longer exists on disk.
func (ts *TrashStore) Prune() {
	if ts == nil || len(ts.Records) == 0 {
		return
	}
	for k := range ts.Records {
		if _, err := os.Lstat(k); os.IsNotExist(err) {
			delete(ts.Records, k)
		}
	}
}

func LoadTrashStore(path string) *TrashStore {
	store := NewTrashStore()
	if path == "" {
		return store
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return store
	}
	_ = json.Unmarshal(data, store)
	if store.Records == nil {
		store.Records = make(map[string]TrashRecord)
	}
	return store
}

func SaveTrashStore(path string, store *TrashStore) error {
	if path == "" || store == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// TrashDir returns the user's ~/.Trash directory path.
func TrashDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".Trash")
}

// TrashItemCount returns the number of user-visible items in trashDir (ignoring .DS_Store).
func TrashItemCount(trashDir string) int {
	if trashDir == "" {
		return 0
	}
	entries, err := os.ReadDir(trashDir)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if e.Name() == ".DS_Store" {
			continue
		}
		count++
	}
	return count
}

// EmptyTrash permanently removes all items inside trashDir.
// Returns the number of removed top-level entries (excluding .DS_Store from count).
func EmptyTrash(trashDir string) (int, error) {
	if trashDir == "" {
		return 0, fmt.Errorf("trash directory is unavailable")
	}
	cleanTrash := filepath.Clean(trashDir)
	if cleanTrash == "/" || cleanTrash == "." {
		return 0, fmt.Errorf("refusing to empty unsafe path %q", trashDir)
	}
	entries, err := os.ReadDir(cleanTrash)
	if err != nil {
		return 0, err
	}
	removed := 0
	var firstErr error
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(cleanTrash, name)
		if err := os.RemoveAll(full); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if name != ".DS_Store" {
			removed++
		}
	}
	return removed, firstErr
}

// RestoreTrashedItem moves trashPath back to targetPath (creating missing parent
// directories and using a collision-safe name if targetPath already exists).
// Returns the final restored path.
func RestoreTrashedItem(trashPath, targetPath string) (string, error) {
	if trashPath == "" || targetPath == "" {
		return "", fmt.Errorf("invalid restore path")
	}
	if _, err := os.Lstat(trashPath); err != nil {
		return "", err
	}
	destDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	finalDst := UniqueDestPath(destDir, filepath.Base(targetPath))
	if err := MovePath(trashPath, finalDst); err != nil {
		return "", err
	}
	return finalDst, nil
}

type emptyTrashDoneMsg struct {
	trashDir string
	removed  int
	err      error
}

func (m Model) activeTrashDir() string {
	if m.trashDir != "" {
		return filepath.Clean(m.trashDir)
	}
	return TrashDir()
}

func (m Model) isInTrash() bool {
	td := m.activeTrashDir()
	if td == "" || IsRemotePath(m.currentDir) {
		return false
	}
	return IsPathInsideDir(m.currentDir, td)
}

func (m Model) isTrashPlace(pl Place) bool {
	td := m.activeTrashDir()
	if td == "" {
		return false
	}
	return filepath.Clean(pl.Path) == filepath.Clean(td)
}

func (m *Model) recordTrashedItem(trashPath, originalPath string) {
	if m.trashStore == nil {
		m.trashStore = NewTrashStore()
	}
	m.trashStore.Record(trashPath, originalPath, time.Now())
	if m.trashStorePath != "" {
		_ = SaveTrashStore(m.trashStorePath, m.trashStore)
	}
}

func (m *Model) removeTrashRecord(trashPath string) {
	if m.trashStore == nil {
		return
	}
	m.trashStore.Remove(trashPath)
	if m.trashStorePath != "" {
		_ = SaveTrashStore(m.trashStorePath, m.trashStore)
	}
}

func (m *Model) openEmptyTrashPrompt() {
	td := m.activeTrashDir()
	if td == "" {
		m.errMsg = "Trash directory is unavailable"
		return
	}
	if _, err := os.Stat(td); err != nil {
		m.errMsg = fmt.Sprintf("Cannot access Trash: %v", err)
		return
	}
	count := TrashItemCount(td)
	if count == 0 {
		m.statusMsg = "Trash is already empty"
		return
	}
	m.openPrompt(promptConfirmEmptyTrash, "", 0, Entry{
		Name: fmt.Sprintf("%d", count),
		Path: td,
	})
}

func (m Model) startEmptyTrash() (tea.Model, tea.Cmd) {
	td := m.activeTrashDir()
	if td == "" {
		m.errMsg = "Trash directory is unavailable"
		return m, nil
	}
	m.errMsg = ""
	m.statusMsg = "Emptying Trash…"

	emptyFn := m.emptyTrashFn
	if emptyFn == nil {
		emptyFn = EmptyTrash
	}
	return m, func() tea.Msg {
		removed, err := emptyFn(td)
		return emptyTrashDoneMsg{
			trashDir: td,
			removed:  removed,
			err:      err,
		}
	}
}

func (m Model) handleEmptyTrashDone(msg emptyTrashDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.errMsg = fmt.Sprintf("Empty Trash failed: %v", msg.err)
		if m.trashStore != nil {
			m.trashStore.Prune()
			if m.trashStorePath != "" {
				_ = SaveTrashStore(m.trashStorePath, m.trashStore)
			}
		}
		m.reloadDir()
		m.refreshSidebarPlaces()
		return m, nil
	}

	if m.trashStore != nil {
		m.trashStore.RemoveUnder(msg.trashDir)
		if m.trashStorePath != "" {
			_ = SaveTrashStore(m.trashStorePath, m.trashStore)
		}
	}

	// If currently inside a now-deleted subdirectory of Trash, return to Trash root.
	if IsPathInsideDir(m.currentDir, msg.trashDir) && filepath.Clean(m.currentDir) != filepath.Clean(msg.trashDir) {
		m.loadDir(msg.trashDir)
	} else {
		m.reloadDir()
	}
	m.marked = make(map[string]bool)
	m.refreshSidebarPlaces()
	m.errMsg = ""
	if msg.removed == 1 {
		m.statusMsg = "Emptied Trash (1 item removed)"
	} else {
		m.statusMsg = fmt.Sprintf("Emptied Trash (%d items removed)", msg.removed)
	}
	return m, nil
}

func (m *Model) putBackTargets(targets []Entry) {
	if len(targets) == 0 {
		m.statusMsg = "No trashed item selected to restore"
		return
	}

	restoreFn := m.restoreTrashFn
	if restoreFn == nil {
		restoreFn = RestoreTrashedItem
	}

	// Single item with no recorded original path: prompt the user for a destination folder.
	if len(targets) == 1 {
		t := targets[0]
		rec, ok := m.trashStore.Lookup(t.Path)
		if !ok {
			defaultDir := m.defaultRestoreDir()
			m.openPrompt(promptRestoreDest, defaultDir, len([]rune(defaultDir)), t)
			return
		}
		restoredTo, err := restoreFn(t.Path, rec.OriginalPath)
		if err != nil {
			m.errMsg = fmt.Sprintf("Put Back failed for %q: %v", t.Name, err)
			return
		}
		delete(m.marked, t.Path)
		m.removeTrashRecord(t.Path)
		m.reloadDir()
		m.refreshSidebarPlaces()
		m.errMsg = ""
		m.statusMsg = fmt.Sprintf("Put back %q → %s", t.Name, shortenHomePath(restoredTo))
		return
	}

	restoredCount := 0
	unknownCount := 0
	for _, t := range targets {
		rec, ok := m.trashStore.Lookup(t.Path)
		if !ok {
			unknownCount++
			continue
		}
		if _, err := restoreFn(t.Path, rec.OriginalPath); err != nil {
			m.errMsg = fmt.Sprintf("Put Back failed for %q: %v", t.Name, err)
			break
		}
		delete(m.marked, t.Path)
		m.removeTrashRecord(t.Path)
		restoredCount++
	}

	m.reloadDir()
	m.refreshSidebarPlaces()
	if m.errMsg != "" {
		return
	}
	switch {
	case restoredCount > 0 && unknownCount > 0:
		m.statusMsg = fmt.Sprintf("Put back %d item(s) (%d had no saved origin)", restoredCount, unknownCount)
	case restoredCount > 0:
		m.statusMsg = fmt.Sprintf("Put back %d item(s)", restoredCount)
	default:
		m.statusMsg = "No saved origin for selected items (select one item and press R to choose a destination)"
	}
}

func (m Model) defaultRestoreDir() string {
	td := m.activeTrashDir()
	if m.prevDir != "" && !IsRemotePath(m.prevDir) && (td == "" || !IsPathInsideDir(m.prevDir, td)) {
		return shortenHomePath(m.prevDir)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		desktop := filepath.Join(home, "Desktop")
		if info, err := os.Stat(desktop); err == nil && info.IsDir() {
			return shortenHomePath(desktop)
		}
		return "~"
	}
	return "/"
}

func (m *Model) restoreToCustomDir(target Entry, rawDir string) {
	destDir := strings.TrimSpace(rawDir)
	if destDir == "" {
		m.errMsg = "Restore destination cannot be empty"
		return
	}
	destDir = filepath.Clean(expandHomePath(destDir))
	targetPath := filepath.Join(destDir, target.Name)

	restoreFn := m.restoreTrashFn
	if restoreFn == nil {
		restoreFn = RestoreTrashedItem
	}
	restoredTo, err := restoreFn(target.Path, targetPath)
	if err != nil {
		m.errMsg = fmt.Sprintf("Restore failed for %q: %v", target.Name, err)
		return
	}
	delete(m.marked, target.Path)
	m.removeTrashRecord(target.Path)
	m.reloadDir()
	m.refreshSidebarPlaces()
	m.errMsg = ""
	m.statusMsg = fmt.Sprintf("Restored %q → %s", target.Name, shortenHomePath(restoredTo))
}
