package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const (
	defaultFrameWidth = 76
	minFrameWidth     = 44
)

// responsiveFrameWidth computes a responsive centered frame width bounded by [minWidth, defaultMax]
// with horizontal breathing room on narrower terminals.
func responsiveFrameWidth(termWidth, defaultMax, minWidth int) int {
	if termWidth <= 0 {
		return defaultMax
	}
	w := termWidth - 4
	if w > defaultMax {
		return defaultMax
	}
	if w < minWidth {
		if termWidth < minWidth {
			if termWidth < 20 {
				return 20
			}
			return termWidth
		}
		return minWidth
	}
	return w
}

// renderFrame wraps content in a fixed-width, left-justified container ready for lipgloss.Place.
func renderFrame(r *lipgloss.Renderer, frameWidth int, content string) string {
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	return r.NewStyle().
		Width(frameWidth).
		Align(lipgloss.Left).
		Render(content)
}

// renderSplitLine places left on the left and right pinned to the right edge of width.
func renderSplitLine(left, right string, width int) string {
	if right == "" {
		return left
	}
	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	gap := width - leftW - rightW
	if gap >= 1 {
		return left + strings.Repeat(" ", gap) + right
	}
	return left + " " + right
}

// renderDivider renders a subtle horizontal rule spanning width columns.
func renderDivider(style lipgloss.Style, width int) string {
	if width <= 0 {
		return ""
	}
	return style.Render(strings.Repeat("─", width))
}

// truncateToWidth truncates s to at most maxWidth visual columns, appending "…" if truncated.
func truncateToWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > maxWidth-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

// shortenHomePath replaces the user's home directory prefix with "~".
func shortenHomePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(path)
	if clean == home {
		return "~"
	}
	if strings.HasPrefix(clean, home+string(filepath.Separator)) {
		return "~" + clean[len(home):]
	}
	return clean
}

// truncatePathLeft trims a path from the left with a leading "…" if it exceeds maxWidth columns.
func truncatePathLeft(path string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if runewidth.StringWidth(path) <= maxWidth {
		return path
	}
	if maxWidth == 1 {
		return "…"
	}
	runes := []rune(path)
	w := 0
	start := len(runes)
	for i := len(runes) - 1; i >= 0; i-- {
		rw := runewidth.RuneWidth(runes[i])
		if w+rw > maxWidth-1 {
			break
		}
		w += rw
		start = i
	}
	return "…" + string(runes[start:])
}
