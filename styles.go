package main

import (
	"github.com/charmbracelet/lipgloss"
)

// Styles holds all Lip Gloss styles bound to the active terminal renderer.
type Styles struct {
	Dir           lipgloss.Style
	File          lipgloss.Style
	SymlinkDir    lipgloss.Style
	SymlinkBroken lipgloss.Style
	Hint          lipgloss.Style
	Path          lipgloss.Style
	Error         lipgloss.Style
	Empty         lipgloss.Style
	Title         lipgloss.Style
	Subtitle      lipgloss.Style
}

// NewStyles creates styles using the given Lip Gloss renderer so color profiles
// are detected from /dev/tty even when stdout is captured by hummingbird.sh.
func NewStyles(r *lipgloss.Renderer) Styles {
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	return Styles{
		Dir:           r.NewStyle().Bold(true),
		File:          r.NewStyle(),
		SymlinkDir:    r.NewStyle().Bold(true).Foreground(lipgloss.Color("6")),
		SymlinkBroken: r.NewStyle().Faint(true).Foreground(lipgloss.Color("1")),
		Hint:          r.NewStyle().Faint(true),
		Path:          r.NewStyle().Faint(true),
		Error:         r.NewStyle().Foreground(lipgloss.Color("1")),
		Empty:         r.NewStyle().Faint(true).Italic(true),
		Title:         r.NewStyle().Bold(true).Underline(true),
		Subtitle:      r.NewStyle().Faint(true),
	}
}
