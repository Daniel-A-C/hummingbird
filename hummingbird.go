package main

import (
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const hintKeys = "asdfghjkl;zxcvbnm,./"

type viewMode int

const (
	viewBrowse viewMode = iota
	viewSettings
)

// Model holds all application state for the Bubble Tea TUI.
type Model struct {
	currentDir   string
	entries      []Entry
	showHidden   bool
	showHints    bool
	selectedFile string
	errMsg       string
	view         viewMode
	width        int
	height       int
	styles       Styles
}

// NewModel initializes a Model starting in startDir.
func NewModel(startDir string, styles Styles) Model {
	m := Model{
		currentDir: startDir,
		showHidden: false,
		showHints:  true,
		view:       viewBrowse,
		styles:     styles,
	}
	m.reloadDir()
	return m
}

// ResultPath returns the path to emit on stdout when Hummingbird exits:
// the selected file path if a file was chosen, otherwise the current directory.
func (m Model) ResultPath() string {
	if m.selectedFile != "" {
		return m.selectedFile
	}
	return m.currentDir
}

func (m Model) frameWidth() int {
	return responsiveFrameWidth(m.width, defaultFrameWidth, minFrameWidth)
}

func (m *Model) reloadDir() {
	entries, err := ReadDirEntries(m.currentDir, m.showHidden)
	if err != nil {
		m.entries = nil
		m.errMsg = fmt.Sprintf("Error reading directory: %v", err)
		return
	}
	m.entries = entries
	m.errMsg = ""
}

func (m *Model) navigateTo(dir string) {
	entries, err := ReadDirEntries(dir, m.showHidden)
	if err != nil {
		m.errMsg = fmt.Sprintf("Cannot open %s: %v", dir, err)
		return
	}
	m.currentDir = dir
	m.entries = entries
	m.errMsg = ""
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		if m.view == viewSettings {
			return m.updateSettings(msg)
		}
		return m.updateBrowse(msg)
	}
	return m, nil
}

func (m Model) updateBrowse(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "esc", "ctrl+c", "q":
		return m, tea.Quit
	case "e":
		parent := ParentDir(m.currentDir)
		if parent != m.currentDir {
			m.navigateTo(parent)
		}
		return m, nil
	case "y":
		m.showHidden = !m.showHidden
		m.reloadDir()
		return m, nil
	case "u":
		m.showHints = !m.showHints
		return m, nil
	case "?":
		m.view = viewSettings
		return m, nil
	}

	if idx := strings.Index(hintKeys, key); idx >= 0 && len(key) == 1 {
		if idx < len(m.entries) {
			entry := m.entries[idx]
			if entry.IsDir {
				m.navigateTo(entry.Path)
				return m, nil
			}
			m.selectedFile = entry.Path
			return m, tea.Quit
		}
	}

	return m, nil
}

func (m Model) View() string {
	var frame string
	if m.view == viewSettings {
		frame = m.renderSettingsView()
	} else {
		frame = m.renderBrowseView()
	}

	if m.width <= 0 || m.height <= 0 {
		return frame
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, frame)
}

func (m Model) renderBrowseView() string {
	fw := m.frameWidth()
	height := m.height
	if height <= 0 {
		height = 28
	}

	headerZone := m.renderHeader(fw)
	locationZone := m.renderLocationCard(fw)

	// Chrome budget: header(1) + locationCard(3) + spacers(2) + divider(1) + status(1) + footer(1) + margin(2)
	maxEntryLines := height - 11
	if maxEntryLines < 5 {
		maxEntryLines = 5
	}
	bodyZone, overflowCount := m.renderEntries(fw, maxEntryLines)

	dividerZone := renderDivider(m.styles.Divider, fw)
	statusZone := m.renderStatusLine(fw, overflowCount)
	footerZone := m.renderFooter(fw)

	parts := []string{
		headerZone,
		locationZone,
		"",
		bodyZone,
		"",
		dividerZone,
	}
	if statusZone != "" {
		parts = append(parts, statusZone)
	}
	parts = append(parts, footerZone)

	assembled := lipgloss.JoinVertical(lipgloss.Left, parts...)
	return renderFrame(m.styles.Renderer, fw, assembled)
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
	pills = append(pills, m.styles.ModePill.Render("HINT"))
	if m.showHidden {
		pills = append(pills, m.styles.WarnPill.Render("HIDDEN"))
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

	displayPath := truncatePathLeft(shortenHomePath(m.currentDir), textWidth)
	styledPath := m.styleBreadcrumb(displayPath)

	return m.styles.LocationBox.Width(boxInnerWidth).Render(styledPath)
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

func (m Model) renderEntries(frameWidth, maxLines int) (string, int) {
	if len(m.entries) == 0 {
		if m.errMsg != "" {
			return "  " + m.styles.Muted.Render("(unable to read directory)"), 0
		}
		return "  " + m.styles.Empty.Render("(empty directory)"), 0
	}

	// Prefix is "  a)  " (6 cols) when hints are shown, or "  " (2 cols) when hidden.
	prefixWidth := 2
	if m.showHints {
		prefixWidth = 6
	}
	maxNameWidth := frameWidth - prefixWidth
	if maxNameWidth < 10 {
		maxNameWidth = 10
	}

	var rows []string
	lineCount := 0
	displayed := 0

	for i, entry := range m.entries {
		if i > 0 && i%5 == 0 {
			if lineCount+2 > maxLines {
				break
			}
			rows = append(rows, "")
			lineCount++
		} else if lineCount >= maxLines {
			break
		}

		name := truncateToWidth(entry.DisplayName(), maxNameWidth)
		styledName := m.styleEntry(entry, name)

		if m.showHints {
			badge := "    "
			if i < len(hintKeys) {
				badge = m.styles.KeyBadge.Render(string(hintKeys[i])+")") + "  "
			}
			rows = append(rows, "  "+badge+styledName)
		} else {
			rows = append(rows, "  "+styledName)
		}

		lineCount++
		displayed++
	}

	overflow := len(m.entries) - displayed
	return strings.Join(rows, "\n"), overflow
}

func (m Model) styleEntry(entry Entry, name string) string {
	switch {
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

func (m Model) renderStatusLine(frameWidth, overflow int) string {
	if m.errMsg != "" {
		return m.styles.Error.Render(truncateToWidth(m.errMsg, frameWidth))
	}
	if overflow > 0 {
		return m.styles.Muted.Render(fmt.Sprintf("+%d more entries not shown", overflow))
	}
	return ""
}

func (m Model) renderFooter(frameWidth int) string {
	parts := []string{
		m.styles.FooterKey.Render("e)") + " Parent",
		m.styles.FooterKey.Render("y)") + " Hidden",
		m.styles.FooterKey.Render("u)") + " Hints",
		m.styles.FooterKey.Render("?)") + " Settings",
		m.styles.FooterKey.Render("q)") + " Quit",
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

	opts := []tea.ProgramOption{tea.WithAltScreen()}
	var renderer *lipgloss.Renderer
	if tty != nil {
		opts = append(opts, tea.WithInput(tty), tea.WithOutput(tty))
		renderer = lipgloss.NewRenderer(tty)
	} else {
		opts = append(opts, tea.WithOutput(os.Stderr))
		renderer = lipgloss.NewRenderer(os.Stderr)
	}

	m := NewModel(startDir, NewStyles(renderer))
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
