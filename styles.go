package main

import (
	"github.com/charmbracelet/lipgloss"
)

// Styles holds all Lip Gloss styles bound to the active terminal renderer.
// Palette follows Corvidae's Dracula-inspired family with a distinct Hummingbird
// emerald/teal (#4EC9B0) primary accent.
type Styles struct {
	Renderer *lipgloss.Renderer

	// Header & status pills
	AppTitle   lipgloss.Style
	Muted      lipgloss.Style
	ModePill   lipgloss.Style
	CursorPill lipgloss.Style
	PagePill   lipgloss.Style
	ActivePill lipgloss.Style
	WarnPill   lipgloss.Style
	OffPill    lipgloss.Style

	// Location breadcrumb card
	LocationBox lipgloss.Style
	PathParent  lipgloss.Style
	PathCurrent lipgloss.Style

	// Directory entries
	Dir           lipgloss.Style
	File          lipgloss.Style
	Executable    lipgloss.Style
	SymlinkDir    lipgloss.Style
	SymlinkFile   lipgloss.Style
	SymlinkBroken lipgloss.Style
	HiddenDir     lipgloss.Style
	HiddenFile    lipgloss.Style
	CloudOnly     lipgloss.Style
	KeyBadge      lipgloss.Style
	CursorMarker  lipgloss.Style
	CursorRow     lipgloss.Style
	MarkBadge     lipgloss.Style
	GitMod        lipgloss.Style
	GitAdd        lipgloss.Style
	GitUntracked  lipgloss.Style
	GitDel        lipgloss.Style
	Meta          lipgloss.Style
	SortPill      lipgloss.Style

	// Chrome, modals & feedback
	CardBox    lipgloss.Style
	PreviewBox lipgloss.Style
	Divider  lipgloss.Style
	Error    lipgloss.Style
	Empty    lipgloss.Style
	Footer   lipgloss.Style
	FooterKey lipgloss.Style
}

// NewStyles creates styles using the given Lip Gloss renderer so color profiles
// are detected from /dev/tty even when stdout is captured by hummingbird.sh.
func NewStyles(r *lipgloss.Renderer) Styles {
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	return Styles{
		Renderer: r,

		AppTitle:   r.NewStyle().Bold(true).Foreground(lipgloss.Color("#4EC9B0")),
		Muted:      r.NewStyle().Foreground(lipgloss.Color("#8E95B4")),
		ModePill:   r.NewStyle().Bold(true).Foreground(lipgloss.Color("#4EC9B0")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),
		CursorPill: r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FF7CCB")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),
		PagePill:   r.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),
		ActivePill: r.NewStyle().Bold(true).Foreground(lipgloss.Color("#50FA7B")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),
		WarnPill:   r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFB86C")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),
		OffPill:    r.NewStyle().Foreground(lipgloss.Color("#8E95B4")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),

		LocationBox: r.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#4EC9B0")).
			Padding(0, 2).
			Align(lipgloss.Left),
		PathParent:  r.NewStyle().Foreground(lipgloss.Color("#8E95B4")),
		PathCurrent: r.NewStyle().Bold(true).Foreground(lipgloss.Color("#F8F8F2")),

		Dir:           r.NewStyle().Bold(true).Foreground(lipgloss.Color("#BD93F9")),
		File:          r.NewStyle().Foreground(lipgloss.Color("#F8F8F2")),
		Executable:    r.NewStyle().Foreground(lipgloss.Color("#50FA7B")),
		SymlinkDir:    r.NewStyle().Bold(true).Foreground(lipgloss.Color("#8BE9FD")),
		SymlinkFile:   r.NewStyle().Foreground(lipgloss.Color("#8BE9FD")),
		SymlinkBroken: r.NewStyle().Italic(true).Foreground(lipgloss.Color("#FF5555")),
		HiddenDir:     r.NewStyle().Bold(true).Foreground(lipgloss.Color("#8E95B4")),
		HiddenFile:    r.NewStyle().Foreground(lipgloss.Color("#8E95B4")),
		CloudOnly:     r.NewStyle().Italic(true).Foreground(lipgloss.Color("#8BE9FD")),
		KeyBadge:      r.NewStyle().Bold(true).Foreground(lipgloss.Color("#4EC9B0")),
		CursorMarker:  r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FF7CCB")),
		CursorRow:     r.NewStyle().Background(lipgloss.Color("#2D3047")).Bold(true),
		MarkBadge:     r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFB86C")),
		GitMod:        r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFB86C")),
		GitAdd:        r.NewStyle().Bold(true).Foreground(lipgloss.Color("#50FA7B")),
		GitUntracked:  r.NewStyle().Bold(true).Foreground(lipgloss.Color("#8BE9FD")),
		GitDel:        r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FF5555")),
		Meta:          r.NewStyle().Foreground(lipgloss.Color("#6272A4")),
		SortPill:      r.NewStyle().Foreground(lipgloss.Color("#BD93F9")).Background(lipgloss.Color("#2D3047")).Padding(0, 1),

		CardBox: r.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#4EC9B0")).
			Padding(1, 2).
			Align(lipgloss.Left),
		PreviewBox: r.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#44475A")).
			Padding(0, 1).
			Align(lipgloss.Left),
		Divider:   r.NewStyle().Foreground(lipgloss.Color("#44475A")),
		Error:     r.NewStyle().Bold(true).Foreground(lipgloss.Color("#FF5555")),
		Empty:     r.NewStyle().Italic(true).Foreground(lipgloss.Color("#8E95B4")),
		Footer:    r.NewStyle().Foreground(lipgloss.Color("#8E95B4")),
		FooterKey: r.NewStyle().Bold(true).Foreground(lipgloss.Color("#4EC9B0")),
	}
}
