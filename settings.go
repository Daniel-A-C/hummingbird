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

	rowHidden := renderSplitLine(
		m.styles.KeyBadge.Render("y)")+"  "+m.styles.File.Render("Show hidden files"),
		togglePill(m.showHidden),
		contentWidth,
	)
	rowHints := renderSplitLine(
		m.styles.KeyBadge.Render("u)")+"  "+m.styles.File.Render("Show key hints"),
		togglePill(m.showHints),
		contentWidth,
	)

	card := m.styles.CardBox.Width(boxInnerWidth).Render(
		strings.Join([]string{rowHidden, "", rowHints}, "\n"),
	)

	divider := renderDivider(m.styles.Divider, fw)
	footer := m.styles.Footer.Render(
		m.styles.FooterKey.Render("y)") + " Toggle hidden  •  " +
			m.styles.FooterKey.Render("u)") + " Toggle hints  •  " +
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
