package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// AppCandidate represents an installed macOS application that can open a file.
type AppCandidate struct {
	Name        string
	Path        string
	IsDefault   bool
	Recommended bool
}

type openWithLoadedMsg struct {
	seq  int
	apps []AppCandidate
	err  error
}

type openWithState struct {
	targets  []Entry
	allApps  []AppCandidate
	filtered []AppCandidate
	query    []rune
	pos      int
	cursor   int
	loading  bool
	errMsg   string
	seq      int
}

const jxaDiscoverAppsScript = `
ObjC.import("AppKit");
function run(argv) {
	var url = $.NSURL.fileURLWithPath(argv[0]);
	var ws = $.NSWorkspace.sharedWorkspace;
	var def = ws.URLForApplicationToOpenURL(url);
	var defPath = def ? ObjC.unwrap(def.path) : "";
	var urls = ws.URLsForApplicationsToOpenURL(url);
	var out = [];
	if (defPath) out.push("DEFAULT\t" + defPath);
	if (urls) {
		for (var i = 0; i < urls.count; i++) {
			var p = ObjC.unwrap(urls.objectAtIndex(i).path);
			if (p && p !== defPath) out.push("COMPAT\t" + p);
		}
	}
	return out.join("\n");
}
`

func appDisplayName(appPath string) string {
	base := filepath.Base(filepath.Clean(appPath))
	return strings.TrimSuffix(base, ".app")
}

// ParseLaunchServicesApps parses the tab-delimited output from our JXA NSWorkspace script.
func ParseLaunchServicesApps(output string) []AppCandidate {
	var apps []AppCandidate
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		kind := strings.TrimSpace(parts[0])
		appPath := filepath.Clean(strings.TrimSpace(parts[1]))
		if appPath == "" || appPath == "." || seen[appPath] {
			continue
		}
		seen[appPath] = true
		apps = append(apps, AppCandidate{
			Name:        appDisplayName(appPath),
			Path:        appPath,
			IsDefault:   kind == "DEFAULT",
			Recommended: true,
		})
	}
	return apps
}

// DefaultAppDirs returns the standard macOS directories containing .app bundles.
func DefaultAppDirs() []string {
	dirs := []string{
		"/Applications",
		"/System/Applications",
		"/System/Applications/Utilities",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

// ScanInstalledApps scans dirs for top-level .app bundles.
func ScanInstalledApps(dirs []string) []AppCandidate {
	var apps []AppCandidate
	seen := make(map[string]bool)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range entries {
			name := de.Name()
			if !strings.HasSuffix(name, ".app") {
				continue
			}
			full := filepath.Clean(filepath.Join(dir, name))
			if seen[full] {
				continue
			}
			seen[full] = true
			apps = append(apps, AppCandidate{
				Name: strings.TrimSuffix(name, ".app"),
				Path: full,
			})
		}
	}
	return apps
}

// MergeAppCandidates combines LaunchServices-recommended apps with all installed apps,
// deduplicating by path and ordering Default -> Recommended (alpha) -> Other (alpha).
func MergeAppCandidates(launchServices, installed []AppCandidate) []AppCandidate {
	seen := make(map[string]bool)
	var defApps, recApps, otherApps []AppCandidate

	for _, a := range launchServices {
		clean := filepath.Clean(a.Path)
		if clean == "" || clean == "." || seen[clean] {
			continue
		}
		seen[clean] = true
		a.Path = clean
		if a.Name == "" {
			a.Name = appDisplayName(clean)
		}
		a.Recommended = true
		if a.IsDefault {
			defApps = append(defApps, a)
		} else {
			recApps = append(recApps, a)
		}
	}

	for _, a := range installed {
		clean := filepath.Clean(a.Path)
		if clean == "" || clean == "." || seen[clean] {
			continue
		}
		seen[clean] = true
		a.Path = clean
		if a.Name == "" {
			a.Name = appDisplayName(clean)
		}
		otherApps = append(otherApps, a)
	}

	sortAlpha := func(list []AppCandidate) {
		sort.SliceStable(list, func(i, j int) bool {
			li := strings.ToLower(list[i].Name)
			lj := strings.ToLower(list[j].Name)
			if li != lj {
				return li < lj
			}
			return list[i].Path < list[j].Path
		})
	}
	sortAlpha(recApps)
	sortAlpha(otherApps)

	out := make([]AppCandidate, 0, len(defApps)+len(recApps)+len(otherApps))
	out = append(out, defApps...)
	out = append(out, recApps...)
	out = append(out, otherApps...)
	return out
}

// DiscoverAppsForFile returns apps capable of opening targetPath on macOS,
// starting with the default and LaunchServices-recommended apps followed by
// other installed apps.
func DiscoverAppsForFile(targetPath string) ([]AppCandidate, error) {
	if runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("Open With app picker is only available on macOS")
	}
	absPath, err := filepath.Abs(targetPath)
	if err != nil {
		absPath = targetPath
	}

	var lsApps []AppCandidate
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", jxaDiscoverAppsScript, absPath)
	if out, runErr := cmd.Output(); runErr == nil {
		lsApps = ParseLaunchServicesApps(string(out))
	}

	installed := ScanInstalledApps(DefaultAppDirs())
	merged := MergeAppCandidates(lsApps, installed)
	if len(merged) == 0 {
		return nil, fmt.Errorf("no macOS applications found")
	}
	return merged, nil
}

// OpenWithApp launches targetPath with the specified macOS application via `open -a`.
func OpenWithApp(appPath, targetPath string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("Open With is only available on macOS")
	}
	return exec.Command("open", "-a", appPath, targetPath).Start()
}

// FilterAppCandidates filters apps by a case-insensitive query, preserving
// Default -> Recommended -> Other ordering while prioritizing prefix matches within each tier.
func FilterAppCandidates(apps []AppCandidate, query string) []AppCandidate {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		out := make([]AppCandidate, len(apps))
		copy(out, apps)
		return out
	}

	type scored struct {
		app   AppCandidate
		tier  int // 0=default, 1=recommended, 2=other
		match int // 0=prefix, 1=substring, 2=fuzzy
	}
	var hits []scored
	for _, a := range apps {
		lowerName := strings.ToLower(a.Name)
		lowerPath := strings.ToLower(a.Path)
		matchKind := -1
		switch {
		case strings.HasPrefix(lowerName, q):
			matchKind = 0
		case strings.Contains(lowerName, q) || strings.Contains(lowerPath, q):
			matchKind = 1
		case fuzzySubseqMatch(lowerName, q):
			matchKind = 2
		}
		if matchKind < 0 {
			continue
		}
		tier := 2
		if a.IsDefault {
			tier = 0
		} else if a.Recommended {
			tier = 1
		}
		hits = append(hits, scored{app: a, tier: tier, match: matchKind})
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].tier != hits[j].tier {
			return hits[i].tier < hits[j].tier
		}
		if hits[i].match != hits[j].match {
			return hits[i].match < hits[j].match
		}
		return strings.ToLower(hits[i].app.Name) < strings.ToLower(hits[j].app.Name)
	})

	out := make([]AppCandidate, len(hits))
	for i, h := range hits {
		out[i] = h.app
	}
	return out
}

func fuzzySubseqMatch(text, pattern string) bool {
	if pattern == "" {
		return true
	}
	pRunes := []rune(pattern)
	pi := 0
	for _, r := range text {
		if r == pRunes[pi] {
			pi++
			if pi == len(pRunes) {
				return true
			}
		}
	}
	return false
}

// openOpenWithPicker opens the Open With picker for the given target entries.
func (m *Model) openOpenWithPicker(targets []Entry) tea.Cmd {
	if len(targets) == 0 {
		m.errMsg = "No item selected to open"
		return nil
	}
	if IsRemotePath(targets[0].Path) {
		m.errMsg = "Open With is only supported for local files"
		return nil
	}

	m.openWith.seq++
	seq := m.openWith.seq
	m.openWith = openWithState{
		targets: targets,
		seq:     seq,
	}
	m.view = viewOpenWith
	m.errMsg = ""
	m.statusMsg = ""

	targetPath := targets[0].Path
	if m.discoverAppsFn != nil {
		apps, err := m.discoverAppsFn(targetPath)
		if err != nil {
			m.openWith.errMsg = err.Error()
		} else {
			m.openWith.allApps = apps
			m.openWith.filtered = FilterAppCandidates(apps, "")
		}
		return nil
	}

	m.openWith.loading = true
	return func() tea.Msg {
		apps, err := DiscoverAppsForFile(targetPath)
		return openWithLoadedMsg{seq: seq, apps: apps, err: err}
	}
}

func (m Model) handleOpenWithLoaded(msg openWithLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.openWith.seq {
		return m, nil
	}
	m.openWith.loading = false
	if msg.err != nil {
		m.openWith.errMsg = msg.err.Error()
		m.openWith.allApps = nil
		m.openWith.filtered = nil
		return m, nil
	}
	m.openWith.errMsg = ""
	m.openWith.allApps = msg.apps
	m.openWith.filtered = FilterAppCandidates(msg.apps, string(m.openWith.query))
	if m.openWith.cursor >= len(m.openWith.filtered) {
		m.openWith.cursor = 0
	}
	return m, nil
}

func (m Model) updateOpenWith(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.view = viewBrowse
		return m, nil
	case "up", "ctrl+k", "shift+tab":
		if len(m.openWith.filtered) > 0 {
			if m.openWith.cursor > 0 {
				m.openWith.cursor--
			} else {
				m.openWith.cursor = len(m.openWith.filtered) - 1
			}
		}
		return m, nil
	case "down", "ctrl+j", "tab":
		if len(m.openWith.filtered) > 0 {
			m.openWith.cursor = (m.openWith.cursor + 1) % len(m.openWith.filtered)
		}
		return m, nil
	case "enter":
		if len(m.openWith.filtered) == 0 || m.openWith.cursor >= len(m.openWith.filtered) {
			return m, nil
		}
		app := m.openWith.filtered[m.openWith.cursor]
		fn := m.openWithAppFn
		if fn == nil {
			fn = OpenWithApp
		}
		opened := 0
		var lastErr error
		for _, t := range m.openWith.targets {
			if err := fn(app.Path, t.Path); err != nil {
				lastErr = err
			} else {
				opened++
			}
		}
		m.view = viewBrowse
		if lastErr != nil && opened == 0 {
			m.errMsg = fmt.Sprintf("Open with %s failed: %v", app.Name, lastErr)
		} else if len(m.openWith.targets) == 1 {
			m.statusMsg = fmt.Sprintf("Opened %q with %s", m.openWith.targets[0].Name, app.Name)
		} else {
			m.statusMsg = fmt.Sprintf("Opened %d item(s) with %s", opened, app.Name)
		}
		return m, nil
	case "left":
		if m.openWith.pos > 0 {
			m.openWith.pos--
		}
		return m, nil
	case "right":
		if m.openWith.pos < len(m.openWith.query) {
			m.openWith.pos++
		}
		return m, nil
	case "home", "ctrl+a":
		m.openWith.pos = 0
		return m, nil
	case "end", "ctrl+e":
		m.openWith.pos = len(m.openWith.query)
		return m, nil
	case "ctrl+u":
		m.openWith.query = nil
		m.openWith.pos = 0
		m.openWith.filtered = FilterAppCandidates(m.openWith.allApps, "")
		m.openWith.cursor = 0
		return m, nil
	case "backspace":
		if m.openWith.pos > 0 && len(m.openWith.query) > 0 {
			m.openWith.query = append(m.openWith.query[:m.openWith.pos-1], m.openWith.query[m.openWith.pos:]...)
			m.openWith.pos--
			m.openWith.filtered = FilterAppCandidates(m.openWith.allApps, string(m.openWith.query))
			m.openWith.cursor = 0
		}
		return m, nil
	case "delete":
		if m.openWith.pos < len(m.openWith.query) {
			m.openWith.query = append(m.openWith.query[:m.openWith.pos], m.openWith.query[m.openWith.pos+1:]...)
			m.openWith.filtered = FilterAppCandidates(m.openWith.allApps, string(m.openWith.query))
			m.openWith.cursor = 0
		}
		return m, nil
	default:
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
			next := make([]rune, 0, len(m.openWith.query)+len(msg.Runes))
			next = append(next, m.openWith.query[:m.openWith.pos]...)
			next = append(next, msg.Runes...)
			next = append(next, m.openWith.query[m.openWith.pos:]...)
			m.openWith.query = next
			m.openWith.pos += len(msg.Runes)
			m.openWith.filtered = FilterAppCandidates(m.openWith.allApps, string(m.openWith.query))
			m.openWith.cursor = 0
		}
	}
	return m, nil
}

func (m Model) renderOpenWithView() string {
	fw := m.frameWidth()

	targetLabel := ""
	if len(m.openWith.targets) == 1 {
		targetLabel = m.openWith.targets[0].Name
	} else if len(m.openWith.targets) > 1 {
		targetLabel = fmt.Sprintf("%d items", len(m.openWith.targets))
	}

	header := renderSplitLine(
		m.styles.AppTitle.Render("hummingbird")+m.styles.Muted.Render("  ·  Open With"),
		m.styles.ModePill.Render("OPEN WITH"),
		fw,
	)

	boxInnerWidth := fw - 2
	if boxInnerWidth < 20 {
		boxInnerWidth = 20
	}
	contentWidth := boxInnerWidth - 4
	if contentWidth < 12 {
		contentWidth = 12
	}

	// Input card
	before := string(m.openWith.query[:m.openWith.pos])
	after := string(m.openWith.query[m.openWith.pos:])
	queryText := m.styles.File.Render(before) +
		m.styles.CursorMarker.Render("▏") +
		m.styles.File.Render(after)
	if len(m.openWith.query) == 0 {
		queryText = m.styles.CursorMarker.Render("▏") + m.styles.Muted.Render("Type to filter apps…")
	}
	inputLine := m.styles.KeyBadge.Render("app ❯ ") + queryText
	targetLine := m.styles.Muted.Render("Target: ") + m.styles.PathCurrent.Render(truncateToWidth(targetLabel, contentWidth-8))
	inputCard := m.styles.LocationBox.Width(boxInnerWidth).Render(
		lipgloss.JoinVertical(lipgloss.Left, targetLine, inputLine),
	)

	// Results list
	maxRows := m.maxEntryLines() - 2
	if maxRows < 6 {
		maxRows = 6
	}
	if maxRows > 18 {
		maxRows = 18
	}

	var rows []string
	switch {
	case m.openWith.loading:
		rows = append(rows, m.styles.Muted.Render("  Discovering installed applications…"))
	case m.openWith.errMsg != "":
		rows = append(rows, m.styles.Error.Render("  "+m.openWith.errMsg))
	case len(m.openWith.filtered) == 0:
		rows = append(rows, m.styles.Muted.Render("  No matching applications"))
	default:
		start := 0
		if m.openWith.cursor >= maxRows {
			start = m.openWith.cursor - maxRows + 1
		}
		end := start + maxRows
		if end > len(m.openWith.filtered) {
			end = len(m.openWith.filtered)
		}

		for i := start; i < end; i++ {
			app := m.openWith.filtered[i]
			selected := i == m.openWith.cursor

			prefix := "  "
			if selected {
				prefix = m.styles.CursorMarker.Render("▸ ")
			}

			var badge string
			switch {
			case app.IsDefault:
				badge = m.styles.ActivePill.Render("DEFAULT")
			case app.Recommended:
				badge = m.styles.ModePill.Render("RECOMMENDED")
			default:
				badge = m.styles.Muted.Render("Other")
			}

			nameW := fw - 20
			if nameW < 14 {
				nameW = 14
			}
			nameStr := truncateToWidth(app.Name, nameW)
			if selected {
				nameStr = m.styles.PathCurrent.Render(nameStr)
			} else {
				nameStr = m.styles.File.Render(nameStr)
			}

			row := renderSplitLine(prefix+nameStr, badge, fw)
			if selected {
				row = m.styles.CursorRow.Width(fw).Render(row)
			}
			rows = append(rows, row)
		}
	}

	body := strings.Join(rows, "\n")
	divider := renderDivider(m.styles.Divider, fw)

	countInfo := fmt.Sprintf("%d app(s)", len(m.openWith.filtered))
	footerParts := []string{
		m.styles.FooterKey.Render("↑/↓)") + " Select",
		m.styles.FooterKey.Render("Enter)") + " Open",
		m.styles.FooterKey.Render("^U)") + " Clear",
		m.styles.FooterKey.Render("Esc)") + " Cancel",
		m.styles.Muted.Render(countInfo),
	}
	footer := m.styles.Footer.Render(strings.Join(footerParts, "  •  "))

	assembled := lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		inputCard,
		"",
		body,
		"",
		divider,
		footer,
	)
	return renderFrame(m.styles.Renderer, fw, assembled)
}
