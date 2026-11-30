package main

import (
	"fmt"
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
	hiddenState := "off"
	if m.showHidden {
		hiddenState = "on"
	}
	hintsState := "off"
	if m.showHints {
		hintsState = "on"
	}

	lines := []string{
		m.styles.Title.Render("Settings"),
		"",
		fmt.Sprintf("%s  Show hidden files: %s", m.styles.Hint.Render("y)"), hiddenState),
		fmt.Sprintf("%s  Show key hints:    %s", m.styles.Hint.Render("u)"), hintsState),
		"",
		m.styles.Subtitle.Render("Press Esc, q, or ? to return"),
	}

	body := strings.Join(lines, "\n")
	if m.width <= 0 || m.height <= 0 {
		return body
	}

	contentHeight := m.height - 1
	if contentHeight < 1 {
		contentHeight = 1
	}

	centered := lipgloss.Place(m.width, contentHeight, lipgloss.Center, lipgloss.Center, body)
	footer := lipgloss.PlaceHorizontal(m.width, lipgloss.Center, m.styles.Path.Render("settings"))
	return centered + "\n" + footer
}
