package main

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const settingsItemCount = 7

func (m *Model) toggleSettingAt(idx int) {
	switch idx {
	case 0:
		m.showHidden = !m.showHidden
		m.reloadDir()
	case 1:
		m.showHints = !m.showHints
	case 2:
		m.foldersFirst = !m.foldersFirst
		m.applySort()
	case 3:
		m.cycleSortField()
	case 4:
		m.sortDesc = !m.sortDesc
		m.applySort()
	case 5:
		m.iconMode = m.iconMode.Next()
	case 6:
		m.previewPane = !m.previewPane
	default:
		return
	}
	m.saveConfig()
}

func (m Model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "q", "?":
		m.view = viewBrowse
		return m, nil
	case "up", "k":
		if m.settingsCursor > 0 {
			m.settingsCursor--
		} else {
			m.settingsCursor = settingsItemCount - 1
		}
		return m, nil
	case "down", "j":
		m.settingsCursor = (m.settingsCursor + 1) % settingsItemCount
		return m, nil
	case "enter", " ", "left", "right", "l":
		m.toggleSettingAt(m.settingsCursor)
		return m, nil
	case "y":
		m.settingsCursor = 0
		m.toggleSettingAt(0)
		return m, nil
	case "u":
		m.settingsCursor = 1
		m.toggleSettingAt(1)
		return m, nil
	case "t":
		m.settingsCursor = 2
		m.toggleSettingAt(2)
		return m, nil
	case "o":
		m.settingsCursor = 3
		m.toggleSettingAt(3)
		return m, nil
	case "r":
		m.settingsCursor = 4
		m.toggleSettingAt(4)
		return m, nil
	case "i":
		m.settingsCursor = 5
		m.toggleSettingAt(5)
		return m, nil
	case "P":
		m.settingsCursor = 6
		m.toggleSettingAt(6)
		return m, nil
	case "R":
		m.applyConfig(DefaultConfig())
		m.saveConfig()
		if m.settingsErr == "" {
			m.settingsStatus = "Reset to defaults"
		}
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

	iconPill := m.styles.OffPill.Render(m.iconMode.Label())
	if m.iconMode != iconsNone {
		iconPill = m.styles.ActivePill.Render(m.iconMode.Label())
	}

	type settingRow struct {
		key   string
		label string
		pill  string
	}
	items := []settingRow{
		{"y)", "Show hidden files", togglePill(m.showHidden)},
		{"u)", "Show key hints", togglePill(m.showHints)},
		{"t)", "Folders first", togglePill(m.foldersFirst)},
		{"o)", "Sort by", m.styles.SortPill.Render(m.sortLabel())},
		{"r)", "Reverse sort order", togglePill(m.sortDesc)},
		{"i)", "File icons", iconPill},
		{"P)", "Miller columns & preview", togglePill(m.previewPane)},
	}

	rows := make([]string, 0, len(items))
	for idx, it := range items {
		lead := "  "
		if idx == m.settingsCursor {
			lead = m.styles.CursorMarker.Render("▸") + " "
		}
		left := lead + m.styles.KeyBadge.Render(it.key) + "  " + m.styles.File.Render(it.label)
		line := renderSplitLine(left, it.pill, contentWidth)
		if idx == m.settingsCursor {
			line = m.styles.CursorRow.Width(contentWidth).Render(line)
		}
		rows = append(rows, line)
	}

	if m.configPath != "" {
		rows = append(rows, "", m.styles.Muted.Render("Config: "+truncatePathLeft(shortenHomePath(m.configPath), contentWidth-8)))
	}

	card := m.styles.CardBox.Width(boxInnerWidth).Render(strings.Join(rows, "\n"))

	divider := renderDivider(m.styles.Divider, fw)

	var statusLine string
	if m.settingsErr != "" {
		statusLine = m.styles.Error.Render(truncateToWidth(m.settingsErr, fw))
	} else if m.settingsStatus != "" {
		statusLine = m.styles.ActivePill.Render("✓") + " " + m.styles.Muted.Render(truncateToWidth(m.settingsStatus, fw-4))
	}

	footer := m.styles.Footer.Render(
		m.styles.FooterKey.Render("↑/↓)") + " Move  •  " +
			m.styles.FooterKey.Render("Enter/Space)") + " Toggle  •  " +
			m.styles.FooterKey.Render("R)") + " Reset  •  " +
			m.styles.FooterKey.Render("Esc/q/?)") + " Back",
	)

	parts := []string{
		header,
		"",
		card,
		"",
		divider,
	}
	if statusLine != "" {
		parts = append(parts, statusLine)
	}
	parts = append(parts, footer)

	assembled := lipgloss.JoinVertical(lipgloss.Left, parts...)
	return renderFrame(m.styles.Renderer, fw, assembled)
}
