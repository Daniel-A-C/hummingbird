package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPrepareDragPaths(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "report.pdf")
	f2 := filepath.Join(dir, "mockup.png")
	sub := filepath.Join(dir, "assets")
	if err := os.WriteFile(f1, []byte("pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := PrepareDragPaths([]string{f1, f1, f2, sub, filepath.Join(dir, "missing.txt")})
	if err != nil {
		t.Fatalf("PrepareDragPaths failed: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 deduplicated existing paths, got %d (%v)", len(got), got)
	}
	if got[0] != f1 || got[1] != f2 || got[2] != sub {
		t.Fatalf("unexpected paths: %v", got)
	}

	if _, err := PrepareDragPaths(nil); err == nil {
		t.Fatalf("expected error on empty paths")
	}

	if _, err := PrepareDragPaths([]string{"sftp://host/home/file.txt"}); err == nil || !strings.Contains(err.Error(), "local files") {
		t.Fatalf("expected remote path error, got %v", err)
	}
}

func TestCtrlXDragOutSingleAndMultiSelect(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "alpha.txt")
	f2 := filepath.Join(dir, "beta.txt")
	if err := os.WriteFile(f1, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.mode = modeCursor

	var captured []string
	m.dragOutFn = func(paths []string) error {
		captured = append([]string(nil), paths...)
		return nil
	}

	// Single item drag via Ctrl+X
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async tea.Cmd from Ctrl+X")
	}
	msg := cmd()
	updated, _ = m.Update(msg)
	m = updated.(Model)

	if len(captured) != 1 || captured[0] != f1 {
		t.Fatalf("expected single file %q, got %v", f1, captured)
	}
	if !strings.Contains(m.statusMsg, "alpha.txt") {
		t.Fatalf("expected status message mentioning alpha.txt, got %q", m.statusMsg)
	}

	// Multi-select drag via marked files
	m.marked = map[string]bool{f1: true, f2: true}
	captured = nil
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async tea.Cmd for marked files")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	if len(captured) != 2 || captured[0] != f1 || captured[1] != f2 {
		t.Fatalf("expected 2 marked files, got %v", captured)
	}
	if !strings.Contains(m.statusMsg, "2 items") {
		t.Fatalf("expected status message mentioning 2 items, got %q", m.statusMsg)
	}
}

func TestCtrlXDragOutErrorHandling(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "slide.key")
	if err := os.WriteFile(f1, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.dragOutFn = func(paths []string) error {
		return errors.New("helper unavailable")
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected tea.Cmd")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	if !strings.Contains(m.errMsg, "helper unavailable") {
		t.Fatalf("expected error message, got errMsg=%q statusMsg=%q", m.errMsg, m.statusMsg)
	}
}

func TestDragOutInCommandPalette(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "deck.pdf")
	if err := os.WriteFile(f1, []byte("pdf"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmds := BuildPaletteCommands()
	matches := FilterPaletteCommands(cmds, "drag slack")
	if len(matches) == 0 || matches[0].ID != "macos.drag_out" {
		t.Fatalf("expected macos.drag_out as top match for 'drag slack', got %v", matches)
	}

	m := NewModel(dir, NewStyles(nil))
	var got []string
	m.dragOutFn = func(paths []string) error {
		got = paths
		return nil
	}

	cmd := matches[0].Run(&m)
	if cmd == nil {
		t.Fatalf("expected palette command to return async tea.Cmd")
	}
	_ = cmd()
	if len(got) != 1 || got[0] != f1 {
		t.Fatalf("expected palette drag_out to pass %q, got %v", f1, got)
	}
}

func TestEnsureMacOSDragHelperCompiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-only native drag helper compilation test")
	}
	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not installed")
	}

	binPath, err := ensureMacOSDragHelper()
	if err != nil {
		t.Fatalf("ensureMacOSDragHelper failed: %v", err)
	}
	info, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("compiled drag helper missing at %s: %v", binPath, err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("compiled drag helper is not executable: %v", info.Mode())
	}

	// Running with no args should exit non-zero cleanly without opening a GUI window.
	out, err := exec.Command(binPath).CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when called without files")
	}
	if !strings.Contains(string(out), "no existing local files") {
		t.Fatalf("unexpected stderr output: %s", string(out))
	}
}
