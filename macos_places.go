package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Place represents a sidebar destination (Favorites, Bookmarks, Recent, or Volumes).
type Place struct {
	Label   string
	Path    string
	Section string
}

// FrecencyRecord tracks visit frequency and recency for a directory.
type FrecencyRecord struct {
	Path      string    `json:"path"`
	Visits    int       `json:"visits"`
	LastVisit time.Time `json:"last_visit"`
}

// FrecencyStore manages directory frecency rankings.
type FrecencyStore struct {
	Records map[string]FrecencyRecord `json:"records"`
}

func NewFrecencyStore() *FrecencyStore {
	return &FrecencyStore{Records: make(map[string]FrecencyRecord)}
}

// FrecencyScore computes a zoxide-style decayed frecency score.
func FrecencyScore(rec FrecencyRecord, now time.Time) float64 {
	age := now.Sub(rec.LastVisit)
	weight := 0.5
	switch {
	case age < time.Hour:
		weight = 4.0
	case age < 24*time.Hour:
		weight = 2.0
	case age < 7*24*time.Hour:
		weight = 1.0
	}
	return float64(rec.Visits) * weight
}

func (fs *FrecencyStore) Record(dir string, now time.Time) {
	if dir == "" {
		return
	}
	clean := filepath.Clean(dir)
	rec := fs.Records[clean]
	rec.Path = clean
	rec.Visits++
	rec.LastVisit = now
	fs.Records[clean] = rec
}

func (fs *FrecencyStore) TopDirs(limit int, now time.Time, exclude map[string]bool) []Place {
	if fs == nil || len(fs.Records) == 0 || limit <= 0 {
		return nil
	}
	type scored struct {
		rec   FrecencyRecord
		score float64
	}
	list := make([]scored, 0, len(fs.Records))
	for _, r := range fs.Records {
		if exclude[r.Path] {
			continue
		}
		if info, err := os.Stat(r.Path); err != nil || !info.IsDir() {
			continue
		}
		list = append(list, scored{rec: r, score: FrecencyScore(r, now)})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].rec.Path < list[j].rec.Path
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]Place, len(list))
	for i, s := range list {
		out[i] = Place{
			Label:   filepath.Base(s.rec.Path),
			Path:    s.rec.Path,
			Section: "Recent",
		}
	}
	return out
}

func LoadFrecency(path string) *FrecencyStore {
	store := NewFrecencyStore()
	if path == "" {
		return store
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return store
	}
	_ = json.Unmarshal(data, store)
	if store.Records == nil {
		store.Records = make(map[string]FrecencyRecord)
	}
	return store
}

func SaveFrecency(path string, store *FrecencyStore) error {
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

func expandHomePath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// BuildSidebarPlaces assembles standard macOS Favorites (including Trash), custom bookmarks,
// frecency-ranked recents, and mounted /Volumes.
func BuildSidebarPlaces(bookmarks []string, frecency *FrecencyStore) []Place {
	return BuildSidebarPlacesWithTrash(bookmarks, frecency, TrashDir())
}

// BuildSidebarPlacesWithTrash is like BuildSidebarPlaces with an explicit Trash directory path.
func BuildSidebarPlacesWithTrash(bookmarks []string, frecency *FrecencyStore, trashDir string) []Place {
	var places []Place
	seen := make(map[string]bool)

	addIfExists := func(label, p, section string) {
		expanded := filepath.Clean(expandHomePath(p))
		if seen[expanded] {
			return
		}
		if info, err := os.Stat(expanded); err == nil && info.IsDir() {
			seen[expanded] = true
			places = append(places, Place{Label: label, Path: expanded, Section: section})
		}
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		addIfExists("Home", home, "Favorites")
		addIfExists("Desktop", filepath.Join(home, "Desktop"), "Favorites")
		addIfExists("Documents", filepath.Join(home, "Documents"), "Favorites")
		addIfExists("Downloads", filepath.Join(home, "Downloads"), "Favorites")
	}
	addIfExists("Applications", "/Applications", "Favorites")
	if trashDir != "" {
		addIfExists("Trash", trashDir, "Favorites")
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, cp := range DiscoverLocalCloudPlaces(home) {
			if !seen[cp.Path] {
				seen[cp.Path] = true
				places = append(places, cp)
			}
		}
	}

	for _, bm := range bookmarks {
		expanded := filepath.Clean(expandHomePath(bm))
		label := filepath.Base(expanded)
		if label == "" || label == "." || label == "/" {
			label = expanded
		}
		addIfExists(label, expanded, "Bookmarks")
	}

	if frecency != nil {
		for _, rec := range frecency.TopDirs(5, time.Now(), seen) {
			seen[rec.Path] = true
			places = append(places, rec)
		}
	}

	if runtime.GOOS == "darwin" {
		if vols, err := os.ReadDir("/Volumes"); err == nil {
			for _, v := range vols {
				volPath := filepath.Join("/Volumes", v.Name())
				// Skip root volume symlink ("Macintosh HD" -> "/")
				if target, err := os.Readlink(volPath); err == nil && filepath.Clean(target) == "/" {
					continue
				}
				addIfExists(v.Name(), volPath, "Volumes")
			}
		}
	}

	return places
}

// OpenWithDefaultApp opens path with the OS default application non-blockingly.
func OpenWithDefaultApp(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", path).Start()
	}
	return exec.Command("xdg-open", path).Start()
}

// RevealInFinder reveals path in macOS Finder (open -R).
func RevealInFinder(path string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("Reveal in Finder is only available on macOS")
	}
	return exec.Command("open", "-R", path).Start()
}

// CopyPathToClipboard copies text to the macOS clipboard via pbcopy.
func CopyPathToClipboard(text string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("pbcopy is only available on macOS")
	}
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// CopyFileToPasteboard copies a file object to the macOS pasteboard so Cmd+V
// pastes the actual file in Finder, Mail, Slack, etc.
func CopyFileToPasteboard(path string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("File pasteboard copy is only available on macOS")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	script := `on run argv
	set the clipboard to (POSIX file (item 1 of argv))
end run`
	return exec.Command("osascript", "-e", script, absPath).Run()
}
