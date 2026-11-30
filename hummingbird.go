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
	if m.view == viewSettings {
		return m.renderSettingsView()
	}
	return m.renderBrowseView()
}

func (m Model) renderBrowseView() string {
	height := m.height
	if height <= 0 {
		height = 24
	}
	width := m.width
	if width <= 0 {
		width = 80
	}

	// Reserve bottom 2 lines for optional error/status line and current directory path.
	maxContentLines := height - 2
	if maxContentLines < 1 {
		maxContentLines = 1
	}

	var rows []string
	if len(m.entries) == 0 {
		if m.errMsg == "" {
			rows = append(rows, m.styles.Empty.Render("(empty)"))
		}
	} else {
		// Determine which entries fit vertically (grouped in blocks of 5 with a blank line between groups).
		visible := make([]Entry, 0, len(m.entries))
		maxNameWidth := 0
		lineCount := 0

		for i, entry := range m.entries {
			if i > 0 && i%5 == 0 {
				lineCount++ // blank separator line
			}
			if lineCount >= maxContentLines {
				break
			}
			visible = append(visible, entry)
			if w := lipgloss.Width(entry.DisplayName()); w > maxNameWidth {
				maxNameWidth = w
			}
			lineCount++
		}

		for i, entry := range visible {
			if i > 0 && i%5 == 0 {
				rows = append(rows, "")
			}

			name := entry.DisplayName()
			var styledName string
			switch {
			case entry.IsBrokenSymlink:
				styledName = m.styles.SymlinkBroken.Render(name)
			case entry.IsDir && entry.IsSymlink:
				styledName = m.styles.SymlinkDir.Render(name)
			case entry.IsDir:
				styledName = m.styles.Dir.Render(name)
			default:
				styledName = m.styles.File.Render(name)
			}

			// Pad name to maxNameWidth so the block aligns cleanly when centered.
			pad := maxNameWidth - lipgloss.Width(name)
			if pad > 0 {
				styledName += strings.Repeat(" ", pad)
			}

			if m.showHints {
				hint := "   "
				if i < len(hintKeys) {
					hint = m.styles.Hint.Render(string(hintKeys[i])+")") + " "
				}
				rows = append(rows, hint+styledName)
			} else {
				rows = append(rows, styledName)
			}
		}
	}

	body := strings.Join(rows, "\n")
	mainArea := lipgloss.Place(width, maxContentLines, lipgloss.Center, lipgloss.Top, body)

	errLine := ""
	if m.errMsg != "" {
		errLine = lipgloss.PlaceHorizontal(width, lipgloss.Center, m.styles.Error.Render(m.errMsg))
	}

	pathLine := lipgloss.PlaceHorizontal(width, lipgloss.Center, m.styles.Path.Render(m.currentDir))
	return mainArea + "\n" + errLine + "\n" + pathLine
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
