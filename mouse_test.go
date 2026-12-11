package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestBuildBreadcrumbSegments(t *testing.T) {
	segs := BuildBreadcrumbSegments("/tmp/alpha/beta/gamma", 80)
	if len(segs) != 5 {
		t.Fatalf("expected 5 segments (/, tmp, alpha, beta, gamma), got %+v", segs)
	}
	if segs[2].Label != "alpha" || segs[2].Path != "/tmp/alpha" {
		t.Fatalf("unexpected segment[2]: %+v", segs[2])
	}
	if segs[4].Label != "gamma" || segs[4].Path != "/tmp/alpha/beta/gamma" {
		t.Fatalf("unexpected segment[4]: %+v", segs[4])
	}

	// Truncated breadcrumb still resolves trailing segments accurately
	trunc := BuildBreadcrumbSegments("/very/long/directory/hierarchy/project/src", 18)
	if len(trunc) == 0 || trunc[len(trunc)-1].Path != "/very/long/directory/hierarchy/project/src" {
		t.Fatalf("expected trailing segment to map to full path, got %+v", trunc)
	}
}

func TestSidebarAndEntryRowMapping(t *testing.T) {
	places := []Place{
		{Label: "Home", Path: "/home", Section: "Favorites"},
		{Label: "Desktop", Path: "/home/Desktop", Section: "Favorites"},
		{Label: "Work", Path: "/work", Section: "Bookmarks"},
	}
	// Row 0: FAVORITES header -> -1
	// Row 1: Home -> 0
	// Row 2: Desktop -> 1
	// Row 3: blank spacer -> -1
	// Row 4: BOOKMARKS header -> -1
	// Row 5: Work -> 2
	want := []int{-1, 0, 1, -1, -1, 2, -1}
	for row, expected := range want {
		if got := SidebarRowToPlaceIndex(places, row); got != expected {
			t.Errorf("SidebarRowToPlaceIndex(row=%d) = %d, want %d", row, got, expected)
		}
	}

	// Entry rows: 0..4 -> 0..4, 5 -> -1 (spacer), 6..10 -> 5..9
	if EntryRowToPageIndex(0) != 0 || EntryRowToPageIndex(4) != 4 || EntryRowToPageIndex(5) != -1 || EntryRowToPageIndex(6) != 5 {
		t.Fatalf("unexpected EntryRowToPageIndex mapping")
	}
}

func TestMouseClickSidebarTabsBreadcrumbsAndEntries(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "sub")
	otherDir := filepath.Join(root, "other")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "hello.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(root, NewStyles(nil))
	defer m.closeWatcher()
	m.width = 120
	m.height = 35
	m.showSidebar = true
	m.sidebarPlaces = []Place{
		{Label: "Root", Path: root, Section: "Favorites"},
		{Label: "Other", Path: otherDir, Section: "Favorites"},
	}

	// 1. Click sidebar place "Other" (row 2: header=0, Root=1, Other=2)
	lay := m.computeBrowseLayout()
	updated, _ := m.Update(tea.MouseMsg{
		X:      lay.originX + 4,
		Y:      lay.originY + lay.bodyY + 2,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	m = updated.(Model)
	if filepath.Clean(m.currentDir) != filepath.Clean(otherDir) {
		t.Fatalf("expected sidebar click to navigate to %q, got %q", otherDir, m.currentDir)
	}

	// 2. Click breadcrumb segment for parent (root)
	lay = m.computeBrowseLayout()
	segs := BuildBreadcrumbSegments(m.currentDir, m.locationBreadcrumbPathWidth(lay.frameW))
	var rootSeg BreadcrumbSegment
	for _, s := range segs {
		if filepath.Clean(s.Path) == filepath.Clean(root) {
			rootSeg = s
			break
		}
	}
	if rootSeg.Path == "" {
		t.Fatalf("could not find root breadcrumb segment in %+v", segs)
	}
	updated, _ = m.Update(tea.MouseMsg{
		X:      lay.originX + 3 + rootSeg.StartX,
		Y:      lay.originY + lay.breadcrumbY,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	m = updated.(Model)
	if filepath.Clean(m.currentDir) != filepath.Clean(root) {
		t.Fatalf("expected breadcrumb click to navigate to %q, got %q", root, m.currentDir)
	}

	// 3. Open a second tab and click tab 1 in tab bar
	m.newTab()
	m.navigateTo(otherDir)
	if m.activeTab != 1 {
		t.Fatalf("expected activeTab=1, got %d", m.activeTab)
	}
	lay = m.computeBrowseLayout()
	updated, _ = m.Update(tea.MouseMsg{
		X:      lay.originX + 2, // Tab 1 pill
		Y:      lay.originY + lay.tabBarY,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	m = updated.(Model)
	if m.activeTab != 0 {
		t.Fatalf("expected tab bar click to switch to tab 0, got %d", m.activeTab)
	}

	// 4. Single-click selects entry 1 ("sub/"), double-click opens it
	m.showSidebar = false
	m.tabs = m.tabs[:1]
	m.activeTab = 0
	lay = m.computeBrowseLayout()
	clickMsg := tea.MouseMsg{
		X:      lay.originX + lay.mainX + 4,
		Y:      lay.originY + lay.bodyY + 1, // entry 1 ("sub/")
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	}
	updated, _ = m.Update(clickMsg)
	m = updated.(Model)
	if m.mode != modeCursor || m.cursor != 1 {
		t.Fatalf("expected single click to select cursor=1 in cursor mode, mode=%v cursor=%d", m.mode, m.cursor)
	}
	updated, _ = m.Update(clickMsg)
	m = updated.(Model)
	if filepath.Clean(m.currentDir) != filepath.Clean(subDir) {
		t.Fatalf("expected double click to open %q, got %q", subDir, m.currentDir)
	}
}

func TestMouseWheelPaginationAndModalScroll(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 25; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%02d.txt", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m := NewModel(dir, NewStyles(nil))
	defer m.closeWatcher()
	m.width = 100
	m.height = 35
	m.mode = modeHint

	// Wheel down in Hint mode paginates to page 1
	updated, _ := m.Update(tea.MouseMsg{X: 50, Y: 15, Button: tea.MouseButtonWheelDown})
	m = updated.(Model)
	if m.page != 1 {
		t.Fatalf("expected wheel down in Hint mode to go to page 1, got %d", m.page)
	}

	// Wheel up paginates back to page 0
	updated, _ = m.Update(tea.MouseMsg{X: 50, Y: 15, Button: tea.MouseButtonWheelUp})
	m = updated.(Model)
	if m.page != 0 {
		t.Fatalf("expected wheel up to return to page 0, got %d", m.page)
	}

	// Wheel down in Command Palette scrolls cursor
	m.openCommandPalette()
	updated, _ = m.Update(tea.MouseMsg{X: 50, Y: 15, Button: tea.MouseButtonWheelDown})
	m = updated.(Model)
	if m.palette.cursor != 1 {
		t.Fatalf("expected palette cursor=1 after wheel down, got %d", m.palette.cursor)
	}
}
