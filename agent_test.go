package main

import (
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
		if got != "clean up" {
			t.Fatalf("expected plain prompt, got %q", got)
		}
	})
}

func TestBuildAgentArgs(t *testing.T) {
	cfg := Config{
		AgentModel:  "flash",
		AgentMode:   "accept-edits",
		AgentEffort: "low",
	}
	args := BuildAgentArgs(cfg, "/tmp/a", "/tmp/b", "organize files")
	expected := []string{
		"--add-dir", "/tmp/b",
		"--model", "flash",
		"--mode", "accept-edits",
		"--effort", "low",
		"-i", "organize files",
	}
	if len(args) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, args)
	}
	for i := range expected {
		if args[i] != expected[i] {
			t.Fatalf("arg[%d]: expected %q, got %q", i, expected[i], args[i])
		}
	}

	// Empty prompt should omit -i
	argsEmpty := BuildAgentArgs(Config{}, "/tmp/a", "", "")
	if len(argsEmpty) != 0 {
		t.Fatalf("expected no args for empty prompt and default config, got %v", argsEmpty)
	}
}

func TestInlineAgentPromptFlowAndReload(t *testing.T) {
	dir := t.TempDir()
	otherDir := t.TempDir()
	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(fileA, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.width = 100
	m.height = 30
	m.marked = map[string]bool{fileA: true}

	// Enable dual-pane with a second directory
	m.toggleDualPane()
	m.tabs[1].currentDir = otherDir

	var captured AgentLaunchSpec
	called := false
	m.resolveAgentBinFn = func(string) string { return "/usr/local/bin/agy" }
	m.execAgentFn = func(spec AgentLaunchSpec) tea.Cmd {
		called = true
		captured = spec
		return func() tea.Msg {
			// Simulate agent creating a new file and deleting fileA
			_ = os.Remove(fileA)
			_ = os.WriteFile(filepath.Join(dir, "created.txt"), []byte("done"), 0o644)
			_ = os.WriteFile(filepath.Join(otherDir, "moved.txt"), []byte("moved"), 0o644)
			return agentDoneMsg{dir: spec.Dir, err: nil}
		}
	}

	// Press '@' to open inline agent prompt bar
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}})
	m = updated.(Model)
	if m.promptKind != promptAgent {
		t.Fatalf("expected promptAgent, got %v", m.promptKind)
	}

	// Type prompt text
	for _, r := range "rename a.txt" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}

	// Submit with Enter
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.promptKind != promptNone {
		t.Fatalf("expected prompt to close after submit")
	}
	if !called {
		t.Fatalf("expected execAgentFn to be called")
	}
	if captured.Binary != "/usr/local/bin/agy" || captured.Dir != dir {
		t.Fatalf("unexpected launch spec: %+v", captured)
	}
	joinedArgs := strings.Join(captured.Args, " ")
	if !strings.Contains(joinedArgs, "--add-dir "+otherDir) {
		t.Fatalf("expected --add-dir %s in args, got %v", otherDir, captured.Args)
	}
	if !strings.Contains(joinedArgs, "-i ") || !strings.Contains(joinedArgs, "a.txt") || !strings.Contains(joinedArgs, "rename a.txt") {
		t.Fatalf("expected contextual -i prompt in args, got %v", captured.Args)
	}

	// Run returned command and feed agentDoneMsg back into Update
	if cmd == nil {
		t.Fatalf("expected non-nil tea.Cmd")
	}
	doneMsg := cmd()
	updated, _ = m.Update(doneMsg)
	m = updated.(Model)

	if m.errMsg != "" {
		t.Fatalf("unexpected error: %s", m.errMsg)
	}
	if !strings.Contains(m.statusMsg, "Antigravity session finished") {
		t.Fatalf("unexpected statusMsg: %q", m.statusMsg)
	}
	// Stale mark on deleted fileA should be cleared
	if m.marked[fileA] {
		t.Fatalf("expected mark on deleted fileA to be cleared")
	}
	// New file should be visible after auto-reload
	foundCreated := false
	for _, e := range m.entries {
		if e.Name == "created.txt" {
			foundCreated = true
			break
		}
	}
	if !foundCreated {
		t.Fatalf("expected created.txt to appear after agent reload")
	}
	// Other dual-pane tab should also have refreshed
	foundMoved := false
	for _, e := range m.tabs[1].entries {
		if e.Name == "moved.txt" {
			foundMoved = true
			break
		}
	}
	if !foundMoved {
		t.Fatalf("expected moved.txt to appear in other dual-pane tab after agent reload")
	}
}

func TestInlineAgentEmptyPromptAndErrors(t *testing.T) {
	dir := t.TempDir()

	t.Run("empty prompt launches interactive agy without -i", func(t *testing.T) {
		m := NewModel(dir, NewStyles(nil))
		var captured AgentLaunchSpec
		m.resolveAgentBinFn = func(string) string { return "/usr/local/bin/agy" }
		m.execAgentFn = func(spec AgentLaunchSpec) tea.Cmd {
			captured = spec
			return nil
		}

		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}})
		m = updated.(Model)
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = updated.(Model)

		if len(captured.Args) != 0 {
			t.Fatalf("expected no args on empty prompt, got %v", captured.Args)
		}
	})

	t.Run("missing binary shows friendly error", func(t *testing.T) {
		m := NewModel(dir, NewStyles(nil))
		m.resolveAgentBinFn = func(string) string { return "" }

		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}})
		m = updated.(Model)
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = updated.(Model)

		if !strings.Contains(m.errMsg, "not found") {
			t.Fatalf("expected not found error, got %q", m.errMsg)
		}
	})

	t.Run("agent non-zero exit reports error", func(t *testing.T) {
		m := NewModel(dir, NewStyles(nil))
		updated, _ := m.Update(agentDoneMsg{dir: dir, err: errors.New("exit status 1")})
		m = updated.(Model)
		if !strings.Contains(m.errMsg, "exit status 1") {
			t.Fatalf("expected exit error, got %q", m.errMsg)
		}
	})
}
