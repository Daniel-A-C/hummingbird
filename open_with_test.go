package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestParseLaunchServicesApps(t *testing.T) {
	raw := strings.Join([]string{
		"DEFAULT\t/Applications/Visual Studio Code.app",
		"COMPAT\t/System/Applications/TextEdit.app",
		"COMPAT\t/Applications/Cursor.app",
		"COMPAT\t/Applications/Visual Studio Code.app", // duplicate
		"",
		"MALFORMED LINE",
	}, "\n")

	apps := ParseLaunchServicesApps(raw)
	if len(apps) != 3 {
		t.Fatalf("expected 3 unique apps, got %d: %+v", len(apps), apps)
	}
	if apps[0].Name != "Visual Studio Code" || !apps[0].IsDefault || !apps[0].Recommended {
		t.Errorf("unexpected first app: %+v", apps[0])
	}
	if apps[1].Name != "TextEdit" || apps[1].IsDefault || !apps[1].Recommended {
		t.Errorf("unexpected second app: %+v", apps[1])
	}
	if apps[2].Name != "Cursor" || apps[2].IsDefault || !apps[2].Recommended {
		t.Errorf("unexpected third app: %+v", apps[2])
	}
}

func TestScanInstalledApps(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Zed.app", "Safari.app", "notes.txt", "Subfolder"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	apps := ScanInstalledApps([]string{dir, dir})
	if len(apps) != 2 {
		t.Fatalf("expected 2 .app bundles, got %d: %+v", len(apps), apps)
	}
	names := map[string]bool{apps[0].Name: true, apps[1].Name: true}
	if !names["Zed"] || !names["Safari"] {
		t.Errorf("expected Zed and Safari, got %+v", apps)
	}
}

func TestMergeAppCandidates(t *testing.T) {
	ls := []AppCandidate{
		{Name: "Preview", Path: "/System/Applications/Preview.app", IsDefault: true, Recommended: true},
		{Name: "Zed", Path: "/Applications/Zed.app", Recommended: true},
		{Name: "Cursor", Path: "/Applications/Cursor.app", Recommended: true},
	}
	installed := []AppCandidate{
		{Name: "Preview", Path: "/System/Applications/Preview.app"}, // duplicate of default
		{Name: "Zed", Path: "/Applications/Zed.app"},               // duplicate of recommended
		{Name: "Slack", Path: "/Applications/Slack.app"},
		{Name: "Figma", Path: "/Applications/Figma.app"},
	}

	merged := MergeAppCandidates(ls, installed)
	want := []string{"Preview", "Cursor", "Zed", "Figma", "Slack"}
	if len(merged) != len(want) {
		t.Fatalf("expected %d apps, got %d: %+v", len(want), len(merged), merged)
	}
	for i, w := range want {
		if merged[i].Name != w {
			t.Errorf("index %d: got %q, want %q", i, merged[i].Name, w)
		}
	}
	if !merged[0].IsDefault || !merged[0].Recommended {
		t.Errorf("expected index 0 to be default+recommended: %+v", merged[0])
	}
	if merged[1].IsDefault || !merged[1].Recommended {
		t.Errorf("expected index 1 to be recommended: %+v", merged[1])
	}
	if merged[3].IsDefault || merged[3].Recommended {
		t.Errorf("expected index 3 to be other: %+v", merged[3])
	}
}

func TestFilterAppCandidates(t *testing.T) {
	apps := []AppCandidate{
		{Name: "TextEdit", Path: "/System/Applications/TextEdit.app", IsDefault: true, Recommended: true},
		{Name: "Visual Studio Code", Path: "/Applications/Visual Studio Code.app", Recommended: true},
		{Name: "Cursor", Path: "/Applications/Cursor.app", Recommended: true},
		{Name: "Xcode", Path: "/Applications/Xcode.app"},
	}

	// Substring match across tiers keeps Recommended ("Visual Studio Code") before Other ("Xcode").
	got := FilterAppCandidates(apps, "code")
	if len(got) != 2 {
		t.Fatalf("expected 2 matches for 'code', got %d: %+v", len(got), got)
	}
	if got[0].Name != "Visual Studio Code" || got[1].Name != "Xcode" {
		t.Errorf("unexpected order: %+v", got)
	}

	// Fuzzy subsequence match ("vsc" -> Visual Studio Code).
	fuzzy := FilterAppCandidates(apps, "vsc")
	if len(fuzzy) != 1 || fuzzy[0].Name != "Visual Studio Code" {
		t.Errorf("expected fuzzy match Visual Studio Code, got %+v", fuzzy)
	}
}

func TestOpenWithPickerFlow(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "readme.md")
	fileB := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(fileA, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.width = 100
	m.height = 30
	m.mode = modeCursor

	m.discoverAppsFn = func(path string) ([]AppCandidate, error) {
		return []AppCandidate{
			{Name: "TextEdit", Path: "/System/Applications/TextEdit.app", IsDefault: true, Recommended: true},
			{Name: "Visual Studio Code", Path: "/Applications/Visual Studio Code.app", Recommended: true},
			{Name: "Firefox", Path: "/Applications/Firefox.app"},
		}, nil
	}

	type launchCall struct {
		appPath    string
		targetPath string
	}
	var calls []launchCall
	m.openWithAppFn = func(appPath, targetPath string) error {
		calls = append(calls, launchCall{appPath: appPath, targetPath: targetPath})
		return nil
	}

	// 1. Open picker with 'A'
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("A")})
	m = updated.(Model)
	if m.view != viewOpenWith {
		t.Fatalf("expected viewOpenWith, got %v", m.view)
	}
	if len(m.openWith.filtered) != 3 {
		t.Fatalf("expected 3 apps, got %d", len(m.openWith.filtered))
	}

	// Render check
	view := m.View()
	if !strings.Contains(view, "OPEN WITH") || !strings.Contains(view, "DEFAULT") || !strings.Contains(view, "Visual Studio Code") {
		t.Errorf("unexpected Open With view output:\n%s", view)
	}

	// 2. Type filter "code"
	for _, r := range "code" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	if len(m.openWith.filtered) != 1 || m.openWith.filtered[0].Name != "Visual Studio Code" {
		t.Fatalf("expected filtered list [Visual Studio Code], got %+v", m.openWith.filtered)
	}

	// 3. Press Enter to launch
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected return to viewBrowse, got %v", m.view)
	}
	if len(calls) != 1 {
		t.Fatalf("expected 1 openWithAppFn call, got %d", len(calls))
	}
	if calls[0].appPath != "/Applications/Visual Studio Code.app" {
		t.Errorf("unexpected appPath: %q", calls[0].appPath)
	}
	if !strings.Contains(m.statusMsg, "Visual Studio Code") {
		t.Errorf("expected status message mentioning Visual Studio Code, got %q", m.statusMsg)
	}

	// 4. Open with ctrl+o and cancel with Esc
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	m = updated.(Model)
	if m.view != viewOpenWith {
		t.Fatalf("expected ctrl+o to open viewOpenWith, got %v", m.view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.view != viewBrowse {
		t.Fatalf("expected Esc to return to viewBrowse, got %v", m.view)
	}
	if len(calls) != 1 {
		t.Fatalf("expected no additional launch on cancel, got %d", len(calls))
	}

	// 5. Multi-select: mark both files, open with 'A', launch default app
	m.marked = map[string]bool{fileA: true, fileB: true}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("A")})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if len(calls) != 3 {
		t.Fatalf("expected 2 additional calls for 2 marked files, total 3, got %d", len(calls))
	}
	if !strings.Contains(m.statusMsg, "2 item(s)") {
		t.Errorf("expected multi-item status message, got %q", m.statusMsg)
	}
}
