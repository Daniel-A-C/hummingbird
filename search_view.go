package main

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type searchMode int

const (
	searchFuzzy searchMode = iota
	searchGrep
)

func (m *Model) openSearch(sm searchMode) {
	m.view = viewSearch
	m.searchMode = sm
	m.searchQuery = nil
	m.searchPos = 0
	m.searchCursor = 0
	m.searchRespectIgnore = true
	m.errMsg = ""
	m.statusMsg = ""

	if sm == searchFuzzy {
		m.searchAllFiles = WalkFiles(m.currentDir, m.searchRespectIgnore, m.showHidden, maxWalkFiles)
		m.searchResults = RankFuzzyResults(m.searchAllFiles, "", 100)
	} else {
		m.searchAllFiles = nil
		m.searchResults = nil
	}
}

func (m *Model) refreshSearchResults() {
	q := string(m.searchQuery)
	if m.searchMode == searchFuzzy {
		m.searchResults = RankFuzzyResults(m.searchAllFiles, q, 100)
	} else {
		m.searchResults = GrepFiles(m.currentDir, q, m.searchRespectIgnore, m.showHidden, maxGrepResults)
	}
	if m.searchCursor >= len(m.searchResults) {
		m.searchCursor = 0
	}
}

func (m Model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		m.view = viewBrowse
		return m, nil
	case tea.KeyUp, tea.KeyCtrlK:
		if len(m.searchResults) > 0 {
			if m.searchCursor > 0 {
				m.searchCursor--
			} else {
				m.searchCursor = len(m.searchResults) - 1
			}
		}
		return m, nil
	case tea.KeyDown, tea.KeyCtrlJ, tea.KeyCtrlN:
		if len(m.searchResults) > 0 {
			m.searchCursor = (m.searchCursor + 1) % len(m.searchResults)
		}
		return m, nil
	case tea.KeyCtrlP:
		if m.searchMode == searchFuzzy && len(m.searchResults) > 0 {
			if m.searchCursor > 0 {
				m.searchCursor--
			} else {
				m.searchCursor = len(m.searchResults) - 1
			}
			return m, nil
		}
		m.openSearch(searchFuzzy)
		return m, nil
	case tea.KeyCtrlG:
		if m.searchMode != searchGrep {
			m.openSearch(searchGrep)
		}
		return m, nil
	case tea.KeyTab:
		// Tab (Ctrl+I) toggles .gitignore respect.
		m.searchRespectIgnore = !m.searchRespectIgnore
		if m.searchMode == searchFuzzy {
			m.searchAllFiles = WalkFiles(m.currentDir, m.searchRespectIgnore, m.showHidden, maxWalkFiles)
		}
		m.refreshSearchResults()
		return m, nil
	case tea.KeyCtrlO:
		// Reveal selected match inside Hummingbird (parent dir, Cursor Mode) without exiting.
		if m.searchCursor >= 0 && m.searchCursor < len(m.searchResults) {
			res := m.searchResults[m.searchCursor]
			m.view = viewBrowse
			if res.IsDir {
				m.navigateTo(res.Path)
			} else {
				m.navigateTo(filepath.Dir(res.Path))
				m.mode = modeCursor
				m.selectEntryByPath(res.Path)
			}
		}
		return m, nil
	case tea.KeyEnter:
		if m.searchCursor >= 0 && m.searchCursor < len(m.searchResults) {
			res := m.searchResults[m.searchCursor]
			if res.IsDir {
				m.view = viewBrowse
				m.navigateTo(res.Path)
				return m, nil
			}
			m.selectedFile = res.Path
			m.selectedLine = res.Line
			return m, tea.Quit
		}
		return m, nil
	case tea.KeyLeft:
		if m.searchPos > 0 {
			m.searchPos--
		}
		return m, nil
	case tea.KeyRight:
		if m.searchPos < len(m.searchQuery) {
			m.searchPos++
		}
		return m, nil
	case tea.KeyHome, tea.KeyCtrlA:
		m.searchPos = 0
		return m, nil
	case tea.KeyEnd, tea.KeyCtrlE:
		m.searchPos = len(m.searchQuery)
		return m, nil
	case tea.KeyCtrlU:
		m.searchQuery = m.searchQuery[m.searchPos:]
		m.searchPos = 0
		m.refreshSearchResults()
		return m, nil
	case tea.KeyBackspace:
		if m.searchPos > 0 {
			m.searchQuery = append(m.searchQuery[:m.searchPos-1], m.searchQuery[m.searchPos:]...)
			m.searchPos--
			m.refreshSearchResults()
		}
		return m, nil
	case tea.KeyDelete:
		if m.searchPos < len(m.searchQuery) {
			m.searchQuery = append(m.searchQuery[:m.searchPos], m.searchQuery[m.searchPos+1:]...)
			m.refreshSearchResults()
		}
		return m, nil
	case tea.KeySpace:
		m.insertSearchRunes([]rune{' '})
		return m, nil
	case tea.KeyRunes:
		m.insertSearchRunes(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m *Model) insertSearchRunes(rs []rune) {
	if len(rs) == 0 {
		return
	}
	updated := make([]rune, 0, len(m.searchQuery)+len(rs))
	updated = append(updated, m.searchQuery[:m.searchPos]...)
	updated = append(updated, rs...)
	updated = append(updated, m.searchQuery[m.searchPos:]...)
	m.searchQuery = updated
	m.searchPos += len(rs)
	m.refreshSearchResults()
}

func (m Model) renderSearchView() string {
	fw := m.frameWidth()

	title := "Fuzzy Find"
	modeBadge := "FIND"
	if m.searchMode == searchGrep {
		title = "Content Search"
		modeBadge = "GREP"
	}

	ignPill := m.styles.ActivePill.Render("IGN: ON")
	if !m.searchRespectIgnore {
		ignPill = m.styles.WarnPill.Render("IGN: OFF")
	}

	header := renderSplitLine(
		m.styles.AppTitle.Render("hummingbird")+m.styles.Muted.Render(fmt.Sprintf("  ·  %s (%d matches)", title, len(m.searchResults))),
		ignPill+" "+m.styles.ModePill.Render(modeBadge),
		fw,
	)

	boxInnerWidth := fw - 2
	if boxInnerWidth < 20 {
		boxInnerWidth = 20
	}
	before := string(m.searchQuery[:m.searchPos])
	after := string(m.searchQuery[m.searchPos:])
	promptPrefix := "❯ "
	if m.searchMode == searchGrep {
		promptPrefix = "grep ❯ "
	}
	inputLine := m.styles.KeyBadge.Render(promptPrefix) +
		m.styles.File.Render(before) +
		m.styles.CursorMarker.Render("▏") +
		m.styles.File.Render(after)
	inputBox := m.styles.LocationBox.Width(boxInnerWidth).Render(inputLine)

	maxRows := m.maxEntryLines()
	if maxRows > 15 {
		maxRows = 15
	}

	var rows []string
	if len(m.searchResults) == 0 {
		if m.searchMode == searchGrep && strings.TrimSpace(string(m.searchQuery)) == "" {
			rows = append(rows, "  "+m.styles.Empty.Render("Type to search file contents…"))
		} else {
			rows = append(rows, "  "+m.styles.Empty.Render("(no matches)"))
		}
	} else {
		// Sliding window centered on searchCursor
		start := 0
		if m.searchCursor >= maxRows {
			start = m.searchCursor - maxRows + 1
		}
		end := start + maxRows
		if end > len(m.searchResults) {
			end = len(m.searchResults)
		}

		for i := start; i < end; i++ {
			res := m.searchResults[i]
			isSel := i == m.searchCursor
			lead := "  "
			if isSel {
				lead = m.styles.CursorMarker.Render("▸") + " "
			}

			var line string
			if m.searchMode == searchGrep {
				loc := fmt.Sprintf("%s:%d", res.RelPath, res.Line)
				maxLoc := fw / 2
				if maxLoc < 20 {
					maxLoc = 20
				}
				loc = truncatePathLeft(loc, maxLoc)
				rem := fw - 2 - lipgloss.Width(loc) - 2
				snippet := ""
				if rem > 6 && res.Snippet != "" {
					snippet = "  " + m.styles.Muted.Render(truncateToWidth(res.Snippet, rem))
				}
				line = lead + m.styles.File.Render(loc) + snippet
			} else {
				disp := res.RelPath
				if res.IsDir {
					disp += "/"
				}
				disp = truncatePathLeft(disp, fw-2)
				if res.IsDir {
					line = lead + m.styles.Dir.Render(disp)
				} else {
					line = lead + m.styles.File.Render(disp)
				}
			}

			if isSel {
				line = m.styles.CursorRow.Width(fw).Render(line)
			}
			rows = append(rows, line)
		}
	}

	divider := renderDivider(m.styles.Divider, fw)
	footer := m.styles.Footer.Render(
		m.styles.FooterKey.Render("Enter)") + " Open  •  " +
			m.styles.FooterKey.Render("Ctrl+O)") + " Reveal  •  " +
			m.styles.FooterKey.Render("Tab)") + " Gitignore  •  " +
			m.styles.FooterKey.Render("Esc)") + " Back",
	)

	assembled := lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		inputBox,
		"",
		strings.Join(rows, "\n"),
		"",
		divider,
		footer,
	)
	return renderFrame(m.styles.Renderer, fw, assembled)
}
