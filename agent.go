package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type agentDoneMsg struct {
	dir string
	err error
}

// AgentLaunchSpec describes an Antigravity CLI (agy) invocation.
type AgentLaunchSpec struct {
	Binary string
	Dir    string
	Args   []string
}

// ResolveAgentBinary finds the agy executable using config override,
// $HUMMINGBIRD_AGENT, PATH lookup, and ~/.local/bin/agy fallback.
func ResolveAgentBinary(configured string) string {
	candidates := []string{
		strings.TrimSpace(configured),
		strings.TrimSpace(os.Getenv("HUMMINGBIRD_AGENT")),
		"agy",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		expanded := expandHomePath(c)
		if strings.ContainsRune(expanded, filepath.Separator) {
			if info, err := os.Stat(expanded); err == nil && !info.IsDir() {
				return expanded
			}
			continue
		}
		if found, err := exec.LookPath(expanded); err == nil && found != "" {
			return found
		}
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		fallback := filepath.Join(home, ".local", "bin", "agy")
		if info, err := os.Stat(fallback); err == nil && !info.IsDir() {
			return fallback
		}
	}
	return ""
}

// BuildAgentPrompt enriches the user's instruction with Hummingbird selection
// and dual-pane context. An empty userPrompt returns "" so agy opens cleanly
// without sending an initial turn.
func BuildAgentPrompt(userPrompt, currentDir, otherPaneDir string, marked []Entry, focused *Entry) string {
	trimmed := strings.TrimSpace(userPrompt)
	if trimmed == "" {
		return ""
	}

	var ctx []string
	if len(marked) > 0 {
		ctx = append(ctx, fmt.Sprintf("Selected items in %s:", currentDir))
		for _, e := range marked {
			name := e.Name
			if e.IsDir {
				name += "/"
			}
			ctx = append(ctx, "- "+name)
		}
	} else if focused != nil && focused.Name != "" {
		name := focused.Name
		if focused.IsDir {
			name += "/"
		}
		ctx = append(ctx, fmt.Sprintf("Focused item in %s: %s", currentDir, name))
	}

	if otherPaneDir != "" && !IsRemotePath(otherPaneDir) && filepath.Clean(otherPaneDir) != filepath.Clean(currentDir) {
		ctx = append(ctx, fmt.Sprintf("Other pane directory: %s", otherPaneDir))
	}

	if len(ctx) == 0 {
		return trimmed
	}
	return strings.Join(ctx, "\n") + "\n\n" + trimmed
}

// BuildAgentArgs constructs the CLI flags for agy from Hummingbird config,
// optional dual-pane directory, and optional initial interactive prompt.
func BuildAgentArgs(cfg Config, currentDir, otherPaneDir, fullPrompt string) []string {
	var args []string
	if otherPaneDir != "" && !IsRemotePath(otherPaneDir) && filepath.Clean(otherPaneDir) != filepath.Clean(currentDir) {
		args = append(args, "--add-dir", otherPaneDir)
	}
	if model := strings.TrimSpace(cfg.AgentModel); model != "" {
		args = append(args, "--model", model)
	}
	if mode := strings.TrimSpace(cfg.AgentMode); mode != "" {
		args = append(args, "--mode", mode)
	}
	if effort := strings.TrimSpace(cfg.AgentEffort); effort != "" {
		args = append(args, "--effort", effort)
	}
	if fullPrompt != "" {
		args = append(args, "-i", fullPrompt)
	}
	return args
}

func (m Model) otherPaneLocalDir() string {
	if !m.dualPane || len(m.tabs) < 2 {
		return ""
	}
	otherIdx := (m.activeTab + 1) % len(m.tabs)
	otherDir := m.tabs[otherIdx].currentDir
	if otherDir == "" || IsRemotePath(otherDir) {
		return ""
	}
	if filepath.Clean(otherDir) == filepath.Clean(m.currentDir) {
		return ""
	}
	return otherDir
}

func (m Model) markedEntries() []Entry {
	if len(m.marked) == 0 {
		return nil
	}
	selected := make([]Entry, 0, len(m.marked))
	for _, e := range m.entries {
		if m.marked[e.Path] {
			selected = append(selected, e)
		}
	}
	return selected
}

func (m Model) launchAgent(userPrompt string) (tea.Model, tea.Cmd) {
	if IsRemotePath(m.currentDir) {
		m.errMsg = "Antigravity agent requires a local directory"
		return m, nil
	}

	resolveFn := m.resolveAgentBinFn
	if resolveFn == nil {
		resolveFn = ResolveAgentBinary
	}
	bin := resolveFn(m.config.AgentBin)
	if bin == "" {
		m.errMsg = "Antigravity CLI (agy) not found in PATH or ~/.local/bin"
		return m, nil
	}

	marked := m.markedEntries()
	var focused *Entry
	if len(marked) == 0 && m.mode == modeCursor && m.cursor >= 0 && m.cursor < len(m.entries) {
		entry := m.entries[m.cursor]
		focused = &entry
	}

	otherDir := m.otherPaneLocalDir()
	fullPrompt := BuildAgentPrompt(userPrompt, m.currentDir, otherDir, marked, focused)
	args := BuildAgentArgs(m.config, m.currentDir, otherDir, fullPrompt)

	spec := AgentLaunchSpec{
		Binary: bin,
		Dir:    m.currentDir,
		Args:   args,
	}

	if m.execAgentFn != nil {
		return m, m.execAgentFn(spec)
	}

	cmd := exec.Command(spec.Binary, spec.Args...)
	cmd.Dir = spec.Dir
	return m, tea.ExecProcess(cmd, func(execErr error) tea.Msg {
		return agentDoneMsg{
			dir: spec.Dir,
			err: execErr,
		}
	})
}

func (m Model) handleAgentDone(msg agentDoneMsg) (tea.Model, tea.Cmd) {
	// Drop any marks whose files were moved or deleted by the agent.
	for path := range m.marked {
		if _, err := os.Lstat(path); err != nil {
			delete(m.marked, path)
		}
	}

	m.reloadDir()
	m.syncActiveTab()

	// If dual-pane is open, refresh the inactive pane as well so cross-pane ops appear immediately.
	if m.dualPane && len(m.tabs) >= 2 {
		otherIdx := (m.activeTab + 1) % len(m.tabs)
		otherTab := &m.tabs[otherIdx]
		if otherTab.currentDir != "" && !IsRemotePath(otherTab.currentDir) {
			if entries, err := m.activeFS().List(otherTab.currentDir, m.showHidden); err == nil {
				otherTab.allEntries = entries
				sorted := append([]Entry(nil), entries...)
				SortEntries(sorted, m.sortField, m.sortDesc, m.foldersFirst)
				otherTab.entries = sorted
			}
		}
	}

	if msg.err != nil {
		m.errMsg = fmt.Sprintf("Antigravity exited with error: %v", msg.err)
		return m, nil
	}
	m.errMsg = ""
	m.statusMsg = "Antigravity session finished"
	return m, nil
}
