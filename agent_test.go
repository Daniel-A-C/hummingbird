package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestBuildAgentPrompt(t *testing.T) {
	t.Run("empty prompt returns empty string", func(t *testing.T) {
		got := BuildAgentPrompt("   ", "/tmp/work", "/tmp/other", []Entry{{Name: "a.txt"}}, nil)
		if got != "" {
			t.Fatalf("expected empty prompt, got %q", got)
		}
	})

	t.Run("marked items and other pane context included", func(t *testing.T) {
		marked := []Entry{
			{Name: "report.pdf", IsDir: false},
			{Name: "assets", IsDir: true},
		}
		got := BuildAgentPrompt("move these to archive", "/tmp/work", "/tmp/other", marked, nil)
		for _, want := range []string{
			"Current directory: /tmp/work",
			"Selected items in /tmp/work:",
			"- report.pdf",
			"- assets/",
			"Other pane directory: /tmp/other",
			"move these to archive",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("expected prompt to contain %q, got:\n%s", want, got)
			}
		}
	})

	t.Run("focused cursor item included when nothing marked", func(t *testing.T) {
		focused := &Entry{Name: "notes.md", IsDir: false}
		got := BuildAgentPrompt("summarize this file", "/tmp/work", "", nil, focused)
		if !strings.Contains(got, "Focused item in /tmp/work: notes.md") {
			t.Fatalf("expected focused item context, got:\n%s", got)
		}
		if !strings.HasSuffix(got, "summarize this file") {
			t.Fatalf("expected prompt to end with user instruction, got:\n%s", got)
		}
	})

	t.Run("same other pane directory is omitted", func(t *testing.T) {
		got := BuildAgentPrompt("clean up", "/tmp/work", "/tmp/work", nil, nil)
		if strings.Contains(got, "Other pane") {
			t.Fatalf("expected other pane line omitted, got %q", got)
		}
		if !strings.HasSuffix(got, "clean up") {
			t.Fatalf("expected prompt to end with clean up, got %q", got)
		}
	})
}

func TestBuildAgentStreamArgs(t *testing.T) {
	t.Run("defaults to YOLO skip permissions", func(t *testing.T) {
		args := BuildAgentStreamArgs(Config{}, "/tmp/a", "/tmp/b", "conv-123", "sort files")
		expected := []string{
			"-p", "sort files",
			"--output-format", "stream-json",
			"--dangerously-skip-permissions",
			"--conversation", "conv-123",
			"--add-dir", "/tmp/b",
		}
		if len(args) != len(expected) {
			t.Fatalf("expected %v, got %v", expected, args)
		}
		for i := range expected {
			if args[i] != expected[i] {
				t.Fatalf("arg[%d]: expected %q, got %q", i, expected[i], args[i])
			}
		}
	})

	t.Run("explicit agent_mode overrides YOLO flag", func(t *testing.T) {
		cfg := Config{
			AgentMode:   "accept-edits",
			AgentModel:  "flash",
			AgentEffort: "low",
		}
		args := BuildAgentStreamArgs(cfg, "/tmp/a", "", "", "rename files")
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "--dangerously-skip-permissions") {
			t.Fatalf("did not expect YOLO flag when agent_mode is explicit: %v", args)
		}
		for _, want := range []string{"--mode accept-edits", "--model flash", "--effort low"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("expected %q in %v", want, args)
			}
		}
	})
}

func TestParseAgentStreamLine(t *testing.T) {
	initLine := `{"event":"init","conversation_id":"conv-abc","init":{"cwd":"/tmp"}}`
	ev, ok := ParseAgentStreamLine(initLine)
	if !ok || ev.Kind != "init" || ev.ConversationID != "conv-abc" {
		t.Fatalf("unexpected init parse: ok=%v ev=%+v", ok, ev)
	}

	toolStart := `{"event":"step_update","step_update":{"conversation_id":"conv-abc","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"mv a.txt b.txt"}}}}`
	ev, ok = ParseAgentStreamLine(toolStart)
	if !ok || ev.Kind != "tool_start" || ev.ToolName != "run_command" || ev.ToolDetail != "mv a.txt b.txt" {
		t.Fatalf("unexpected tool_start parse: ok=%v ev=%+v", ok, ev)
	}

	toolDone := `{"event":"step_update","step_update":{"conversation_id":"conv-abc","step_index":2,"state":"DONE","step_type":"tool","tool_name":"run_command","duration_seconds":0.42}}`
	ev, ok = ParseAgentStreamLine(toolDone)
	if !ok || ev.Kind != "tool_done" || ev.DurationSeconds != 0.42 {
		t.Fatalf("unexpected tool_done parse: ok=%v ev=%+v", ok, ev)
	}

	delta := `{"event":"step_update","step_update":{"conversation_id":"conv-abc","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"Renamed [a.txt](file:///tmp/a.txt)."}}`
	ev, ok = ParseAgentStreamLine(delta)
	if !ok || ev.Kind != "text_delta" || ev.TextDelta != "Renamed [a.txt](file:///tmp/a.txt)." {
		t.Fatalf("unexpected text_delta parse: ok=%v ev=%+v", ok, ev)
	}
	if got := simplifyAgentText(ev.TextDelta); got != "Renamed a.txt." {
		t.Fatalf("expected simplified link, got %q", got)
	}

	res := `{"event":"result","result":{"conversation_id":"conv-abc","status":"SUCCESS","response":"Done"}}`
	ev, ok = ParseAgentStreamLine(res)
	if !ok || ev.Kind != "result" || ev.Status != "SUCCESS" {
		t.Fatalf("unexpected result parse: ok=%v ev=%+v", ok, ev)
	}

	if _, ok := ParseAgentStreamLine("not json"); ok {
		t.Fatalf("expected non-json line to be ignored")
	}
}

func TestAgentSidePaneStreamingAndMultiTurn(t *testing.T) {
	dir := t.TempDir()
	otherDir := t.TempDir()
	fileA := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(fileA, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.width = 120
	m.height = 30
	m.marked = map[string]bool{fileA: true}
	m.toggleDualPane()
	m.tabs[1].currentDir = otherDir

	var specs []AgentLaunchSpec
	m.resolveAgentBinFn = func(string) string { return "/usr/local/bin/agy" }
	m.streamAgentFn = func(ctx context.Context, runID int, spec AgentLaunchSpec) <-chan tea.Msg {
		specs = append(specs, spec)
		ch := make(chan tea.Msg, 10)
		ch <- agentStreamEventMsg{runID: runID, event: AgentStreamEvent{Kind: "init", ConversationID: "conv-xyz"}}
		ch <- agentStreamEventMsg{runID: runID, event: AgentStreamEvent{Kind: "tool_start", StepIndex: 1, ToolName: "run_command", ToolDetail: "mv a.txt renamed.txt"}}
		// Mutate filesystem before tool_done to verify live reload!
		_ = os.Rename(fileA, filepath.Join(dir, "renamed.txt"))
		ch <- agentStreamEventMsg{runID: runID, event: AgentStreamEvent{Kind: "tool_done", StepIndex: 1, ToolName: "run_command", DurationSeconds: 0.2}}
		ch <- agentStreamEventMsg{runID: runID, event: AgentStreamEvent{Kind: "text_delta", StepIndex: 2, TextDelta: "Done! Renamed a.txt."}}
		ch <- agentStreamEventMsg{runID: runID, event: AgentStreamEvent{Kind: "result", ConversationID: "conv-xyz", Status: "SUCCESS"}}
		ch <- agentStreamDoneMsg{runID: runID, dir: spec.Dir, err: nil}
		close(ch)
		return ch
	}

	// Press '@' to open and focus Agent side pane
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}})
	m = updated.(Model)
	if !m.agentPane.open || !m.agentPane.focused {
		t.Fatalf("expected agent pane open and focused, got %+v", m.agentPane)
	}

	// Type prompt and submit
	for _, r := range "rename a.txt" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if !m.agentPane.running || len(specs) != 1 {
		t.Fatalf("expected streaming turn started, running=%v specs=%d", m.agentPane.running, len(specs))
	}
	joined := strings.Join(specs[0].Args, " ")
	if !strings.Contains(joined, "--dangerously-skip-permissions") || !strings.Contains(joined, "--add-dir "+otherDir) {
		t.Fatalf("unexpected stream args: %v", specs[0].Args)
	}

	// Drain streamed messages through Update
	for m.agentPane.eventCh != nil {
		msg, ok := <-m.agentPane.eventCh
		if !ok {
			break
		}
		updated, _ = m.Update(msg)
		m = updated.(Model)
	}

	if m.agentPane.running {
		t.Fatalf("expected running=false after done")
	}
	if m.agentPane.conversationID != "conv-xyz" {
		t.Fatalf("expected conversationID conv-xyz, got %q", m.agentPane.conversationID)
	}
	if m.marked[fileA] {
		t.Fatalf("expected stale mark on renamed fileA cleared")
	}

	foundRenamed := false
	for _, e := range m.entries {
		if e.Name == "renamed.txt" {
			foundRenamed = true
			break
		}
	}
	if !foundRenamed {
		t.Fatalf("expected renamed.txt to appear after live reload")
	}

	// Verify View renders cleanly with side pane content
	view := m.View()
	if !strings.Contains(view, "Antigravity") || !strings.Contains(view, "Renamed a.txt.") {
		t.Fatalf("expected rendered view to include Antigravity pane and response")
	}

	// Second turn should automatically include --conversation conv-xyz
	for _, r := range "now list it" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if len(specs) != 2 || !strings.Contains(strings.Join(specs[1].Args, " "), "--conversation conv-xyz") {
		t.Fatalf("expected second turn to resume conv-xyz, got %v", specs[1].Args)
	}
	// Drain second turn
	for m.agentPane.eventCh != nil {
		msg, ok := <-m.agentPane.eventCh
		if !ok {
			break
		}
		updated, _ = m.Update(msg)
		m = updated.(Model)
	}

	// Ctrl+O launches interactive agy resuming conv-xyz
	var interactiveSpec AgentLaunchSpec
	m.execAgentFn = func(spec AgentLaunchSpec) tea.Cmd {
		interactiveSpec = spec
		return nil
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	m = updated.(Model)
	if !strings.Contains(strings.Join(interactiveSpec.Args, " "), "--conversation conv-xyz") {
		t.Fatalf("expected Ctrl+O to resume conv-xyz, got %v", interactiveSpec.Args)
	}

	// Ctrl+N resets conversation
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	m = updated.(Model)
	if m.agentPane.conversationID != "" || len(m.agentPane.messages) != 0 {
		t.Fatalf("expected Ctrl+N to reset conversation")
	}

	// Esc unfocuses pane (keeps it open), second Esc closes pane
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if !m.agentPane.open || m.agentPane.focused {
		t.Fatalf("expected first Esc to unfocus while keeping pane open")
	}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.agentPane.open || cmd != nil {
		t.Fatalf("expected second Esc to close pane without quitting")
	}
}

func TestAgentSidePaneErrorHandling(t *testing.T) {
	dir := t.TempDir()
	m := NewModel(dir, NewStyles(nil))
	m.openAndFocusAgentPane()
	m.resolveAgentBinFn = func(string) string { return "" }

	for _, r := range "do something" {
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if len(m.agentPane.messages) == 0 || m.agentPane.messages[0].kind != agentMsgError {
		t.Fatalf("expected missing binary error message in pane, got %+v", m.agentPane.messages)
	}

	// Stream error recorded cleanly
	m.agentPane.running = true
	m.agentPane.runID = 5
	updated, _ = m.Update(agentStreamDoneMsg{runID: 5, dir: dir, err: errors.New("boom")})
	m = updated.(Model)
	if m.agentPane.running {
		t.Fatalf("expected running=false after error")
	}
	if !strings.Contains(m.errMsg, "boom") {
		t.Fatalf("expected errMsg to contain boom, got %q", m.errMsg)
	}
}

func TestRenderMarkdownLines(t *testing.T) {
	s := NewStyles(nil)

	t.Run("parses inline spans and preserves snake_case", func(t *testing.T) {
		spans := parseInlineMarkdown("Use **bold**, *italic*, `my_var_name`, and [agent.go](file:///tmp/agent.go) with foo_bar_baz")
		var kinds []mdSpanKind
		var texts []string
		for _, sp := range spans {
			kinds = append(kinds, sp.kind)
			texts = append(texts, sp.text)
		}
		joined := strings.Join(texts, "")
		if !strings.Contains(joined, "bold") || !strings.Contains(joined, "italic") || !strings.Contains(joined, "my_var_name") || !strings.Contains(joined, "agent.go") || !strings.Contains(joined, "foo_bar_baz") {
			t.Fatalf("unexpected inline parse texts: %q", joined)
		}
		if strings.Contains(joined, "file:///") {
			t.Fatalf("expected file:// URL to be stripped from link label, got %q", joined)
		}
		hasBold, hasItalic, hasCode, hasLink := false, false, false, false
		for _, k := range kinds {
			switch k {
			case mdSpanBold:
				hasBold = true
			case mdSpanItalic:
				hasItalic = true
			case mdSpanCode:
				hasCode = true
			case mdSpanLink:
				hasLink = true
			}
		}
		if !hasBold || !hasItalic || !hasCode || !hasLink {
			t.Fatalf("expected bold/italic/code/link spans, got kinds=%v", kinds)
		}
	})

	t.Run("renders headings, lists, blockquotes, and fenced code blocks", func(t *testing.T) {
		md := strings.Join([]string{
			"# Summary",
			"",
			"- First **important** item",
			"1. Step one with `ls -la`",
			"> Quick note",
			"```go",
			"fmt.Println(\"hi\")",
			"```",
		}, "\n")

		lines := renderMarkdownLines(md, 40, s)
		joined := strings.Join(lines, "\n")
		for _, want := range []string{"Summary", "• ", "important", "1. ", "ls -la", "│ ", "─ go ─", "Println"} {
			if !strings.Contains(joined, want) {
				t.Errorf("expected rendered markdown to contain %q, got:\n%s", want, joined)
			}
		}
	})

	t.Run("handles unclosed code fence mid-stream gracefully", func(t *testing.T) {
		md := "```sh\necho hello"
		lines := renderMarkdownLines(md, 40, s)
		joined := strings.Join(lines, "\n")
		if !strings.Contains(joined, "echo") || !strings.Contains(joined, "hello") {
			t.Fatalf("expected unclosed code block to still render, got:\n%s", joined)
		}
	})
}
