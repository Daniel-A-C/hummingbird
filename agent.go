package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type agentDoneMsg struct {
	dir string
	err error
}

type agentStreamEventMsg struct {
	runID int
	event AgentStreamEvent
}

type agentStreamDoneMsg struct {
	runID int
	dir   string
	err   error
}

type agentSpinnerTickMsg struct {
	runID int
}

// AgentLaunchSpec describes an Antigravity CLI (agy) invocation.
type AgentLaunchSpec struct {
	Binary string
	Dir    string
	Args   []string
}

// AgentStreamEvent is a normalized event parsed from `agy --output-format stream-json`.
type AgentStreamEvent struct {
	Kind            string // "init", "tool_start", "tool_done", "text_delta", "result"
	ConversationID  string
	StepIndex       int
	TextDelta       string
	ToolName        string
	ToolDetail      string
	DurationSeconds float64
	Status          string
	Response        string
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
// and dual-pane context. An empty userPrompt returns "" so interactive agy opens cleanly.
func BuildAgentPrompt(userPrompt, currentDir, otherPaneDir string, marked []Entry, focused *Entry) string {
	trimmed := strings.TrimSpace(userPrompt)
	if trimmed == "" {
		return ""
	}

	var ctx []string
	ctx = append(ctx, fmt.Sprintf("Current directory: %s", currentDir))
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

	return strings.Join(ctx, "\n") + "\n\n" + trimmed
}

// BuildAgentArgs constructs the CLI flags for an interactive agy handoff.
func BuildAgentArgs(cfg Config, currentDir, otherPaneDir, fullPrompt string) []string {
	var args []string
	if otherPaneDir != "" && !IsRemotePath(otherPaneDir) && filepath.Clean(otherPaneDir) != filepath.Clean(currentDir) {
		args = append(args, "--add-dir", otherPaneDir)
	}
	if model := strings.TrimSpace(cfg.AgentModel); model != "" {
		args = append(args, "--model", model)
	}
	if mode := strings.TrimSpace(cfg.AgentMode); mode != "" {
		if strings.EqualFold(mode, "yolo") {
			args = append(args, "--dangerously-skip-permissions")
		} else {
			args = append(args, "--mode", mode)
		}
	}
	if effort := strings.TrimSpace(cfg.AgentEffort); effort != "" {
		args = append(args, "--effort", effort)
	}
	if fullPrompt != "" {
		args = append(args, "-i", fullPrompt)
	}
	return args
}

// BuildAgentStreamArgs constructs CLI flags for a streaming headless turn inside
// Hummingbird's persistent Agent side pane. Defaults to YOLO permissions
// (--dangerously-skip-permissions) unless agent_mode is explicitly configured.
func BuildAgentStreamArgs(cfg Config, currentDir, otherPaneDir, conversationID, fullPrompt string) []string {
	args := []string{
		"-p", fullPrompt,
		"--output-format", "stream-json",
	}

	mode := strings.TrimSpace(cfg.AgentMode)
	if mode == "" || strings.EqualFold(mode, "yolo") {
		args = append(args, "--dangerously-skip-permissions")
	} else {
		args = append(args, "--mode", mode)
	}

	if conversationID != "" {
		args = append(args, "--conversation", conversationID)
	}
	if otherPaneDir != "" && !IsRemotePath(otherPaneDir) && filepath.Clean(otherPaneDir) != filepath.Clean(currentDir) {
		args = append(args, "--add-dir", otherPaneDir)
	}
	if model := strings.TrimSpace(cfg.AgentModel); model != "" {
		args = append(args, "--model", model)
	}
	if effort := strings.TrimSpace(cfg.AgentEffort); effort != "" {
		args = append(args, "--effort", effort)
	}
	return args
}

type rawStreamEnvelope struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	StepUpdate     *struct {
		ConversationID  string  `json:"conversation_id"`
		StepIndex       int     `json:"step_index"`
		State           string  `json:"state"`
		StepType        string  `json:"step_type"`
		TextDelta       string  `json:"text_delta"`
		ToolName        string  `json:"tool_name"`
		DurationSeconds float64 `json:"duration_seconds"`
		ToolInfo        *struct {
			Name       string         `json:"name"`
			Parameters map[string]any `json:"parameters"`
		} `json:"tool_info"`
	} `json:"step_update"`
	Result *struct {
		ConversationID  string  `json:"conversation_id"`
		Status          string  `json:"status"`
		Response        string  `json:"response"`
		DurationSeconds float64 `json:"duration_seconds"`
	} `json:"result"`
}

// ParseAgentStreamLine parses a single NDJSON line from `agy --output-format stream-json`.
func ParseAgentStreamLine(line string) (AgentStreamEvent, bool) {
	line = strings.TrimSpace(line)
	if line == "" || !strings.HasPrefix(line, "{") {
		return AgentStreamEvent{}, false
	}

	var env rawStreamEnvelope
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		return AgentStreamEvent{}, false
	}

	switch env.Event {
	case "init":
		if env.ConversationID == "" {
			return AgentStreamEvent{}, false
		}
		return AgentStreamEvent{
			Kind:           "init",
			ConversationID: env.ConversationID,
		}, true

	case "step_update":
		su := env.StepUpdate
		if su == nil {
			return AgentStreamEvent{}, false
		}
		switch su.StepType {
		case "agent_response":
			if su.TextDelta == "" {
				return AgentStreamEvent{}, false
			}
			return AgentStreamEvent{
				Kind:           "text_delta",
				ConversationID: su.ConversationID,
				StepIndex:      su.StepIndex,
				TextDelta:      su.TextDelta,
			}, true

		case "tool":
			name := su.ToolName
			var detail string
			if su.ToolInfo != nil {
				if name == "" {
					name = su.ToolInfo.Name
				}
				detail = extractToolDetail(su.ToolInfo.Parameters)
			}
			kind := "tool_start"
			if su.State == "DONE" {
				kind = "tool_done"
			}
			return AgentStreamEvent{
				Kind:            kind,
				ConversationID:  su.ConversationID,
				StepIndex:       su.StepIndex,
				ToolName:        name,
				ToolDetail:      detail,
				DurationSeconds: su.DurationSeconds,
			}, true
		}

	case "result":
		if env.Result == nil {
			return AgentStreamEvent{}, false
		}
		return AgentStreamEvent{
			Kind:            "result",
			ConversationID:  env.Result.ConversationID,
			Status:          env.Result.Status,
			Response:        env.Result.Response,
			DurationSeconds: env.Result.DurationSeconds,
		}, true
	}

	return AgentStreamEvent{}, false
}

func extractToolDetail(params map[string]any) string {
	if len(params) == 0 {
		return ""
	}
	keys := []string{
		"CommandLine", "command", "Path", "TargetFile", "AbsolutePath",
		"DirectoryPath", "SearchPath", "Query", "Pattern",
	}
	for _, k := range keys {
		if v, ok := params[k]; ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func startAgentStream(ctx context.Context, runID int, spec AgentLaunchSpec) <-chan tea.Msg {
	ch := make(chan tea.Msg, 64)
	go func() {
		defer close(ch)

		cmd := exec.CommandContext(ctx, spec.Binary, spec.Args...)
		cmd.Dir = spec.Dir

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			ch <- agentStreamDoneMsg{runID: runID, dir: spec.Dir, err: err}
			return
		}
		var stderrBuf bytes.Buffer
		cmd.Stderr = &stderrBuf

		if err := cmd.Start(); err != nil {
			ch <- agentStreamDoneMsg{runID: runID, dir: spec.Dir, err: err}
			return
		}

		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			if ev, ok := ParseAgentStreamLine(scanner.Text()); ok {
				ch <- agentStreamEventMsg{runID: runID, event: ev}
			}
		}

		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			ch <- agentStreamDoneMsg{runID: runID, dir: spec.Dir, err: context.Canceled}
			return
		}
		if waitErr != nil {
			errText := strings.TrimSpace(stderrBuf.String())
			if errText != "" {
				waitErr = fmt.Errorf("%v: %s", waitErr, errText)
			}
			ch <- agentStreamDoneMsg{runID: runID, dir: spec.Dir, err: waitErr}
			return
		}
		ch <- agentStreamDoneMsg{runID: runID, dir: spec.Dir, err: nil}
	}()
	return ch
}

func waitAgentStreamCmd(ch <-chan tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func agentSpinnerTickCmd(runID int) tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return agentSpinnerTickMsg{runID: runID}
	})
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

func (m *Model) refreshAfterAgentChange() {
	for path := range m.marked {
		if _, err := os.Lstat(path); err != nil {
			delete(m.marked, path)
		}
	}

	m.reloadDir()
	m.syncActiveTab()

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
}

func (m Model) launchInteractiveAgent(userPrompt, conversationID string) (tea.Model, tea.Cmd) {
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
	if conversationID != "" {
		args = append([]string{"--conversation", conversationID}, args...)
	}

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
	m.refreshAfterAgentChange()
	if msg.err != nil {
		m.errMsg = fmt.Sprintf("Antigravity exited with error: %v", msg.err)
		return m, nil
	}
	m.errMsg = ""
	m.statusMsg = "Antigravity session finished"
	return m, nil
}
