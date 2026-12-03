package main

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m Model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "q", "?":
		m.view = viewBrowse
		return m, nil
	case "y":
		m.showHidden = !m.showHidden
		m.reloadDir()
		return m, nil
	case "u":
		m.showHints = !m.showHints
		return m, nil
	case "o":
		m.cycleSortField()
		return m, nil
	case "r":
		m.sortDesc = !m.sortDesc
		m.applySort()
		return m, nil
	case "t":
		m.foldersFirst = !m.foldersFirst
		m.applySort()
		return m, nil
	case "i":
		m.iconMode = m.iconMode.Next()
		return m, nil
	}
	return m, nil
}

func (m Model) renderSettingsView() string {
	fw := m.frameWidth()

	header := renderSplitLine(
		m.styles.AppTitle.Render("hummingbird")+m.styles.Muted.Render("  ·  Settings"),
		m.styles.ModePill.Render("SETTINGS"),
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

	togglePill := func(on bool) string {
		if on {
			return m.styles.ActivePill.Render("ON")
		}
		return m.styles.OffPill.Render("OFF")
	}

	row := func(key, label, pill string) string {
		return renderSplitLine(
			m.styles.KeyBadge.Render(key)+"  "+m.styles.File.Render(label),
			pill,
			contentWidth,
		)
	}

	iconPill := m.styles.OffPill.Render(m.iconMode.Label())
	if m.iconMode != iconsNone {
		iconPill = m.styles.ActivePill.Render(m.iconMode.Label())
	}

	rows := []string{
		row("y)", "Show hidden files", togglePill(m.showHidden)),
		row("u)", "Show key hints", togglePill(m.showHints)),
		row("t)", "Folders first", togglePill(m.foldersFirst)),
		row("o)", "Sort by", m.styles.SortPill.Render(m.sortLabel())),
		row("r)", "Reverse sort order", togglePill(m.sortDesc)),
		row("i)", "File icons", iconPill),
	}

	card := m.styles.CardBox.Width(boxInnerWidth).Render(strings.Join(rows, "\n"))

	divider := renderDivider(m.styles.Divider, fw)
	footer := m.styles.Footer.Render(
		m.styles.FooterKey.Render("y/u/t/o/r/i)") + " Toggle  •  " +
			m.styles.FooterKey.Render("Esc / q / ?)") + " Back",
	)

	assembled := lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		"",
		card,
		"",
		divider,
		footer,
	)

	return renderFrame(m.styles.Renderer, fw, assembled)
}
