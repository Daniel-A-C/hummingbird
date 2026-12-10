package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type agentMsgKind int

const (
	agentMsgUser agentMsgKind = iota
	agentMsgAssistant
	agentMsgTool
	agentMsgError
	agentMsgSystem
)

type agentMessage struct {
	kind       agentMsgKind
	text       string
	runID      int
	stepIndex  int
	toolName   string
	toolDetail string
	toolDone   bool
	duration   float64
}

type agentPaneState struct {
	open           bool
	focused        bool
	conversationID string
	messages       []agentMessage
	input          []rune
	inputPos       int
	scrollOffset   int
	running        bool
	runID          int
	spinnerIdx     int
	cancel         context.CancelFunc
	eventCh        <-chan tea.Msg
}

var (
	agentSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	mdFileLinkRe       = regexp.MustCompile(`\[([^\]]+)\]\(file://[^)]+\)`)
)

func (m *Model) openAndFocusAgentPane() {
	m.agentPane.open = true
	m.agentPane.focused = true
	m.sidebarFocused = false
	m.errMsg = ""
}

func (m *Model) closeAgentPane() {
	m.agentPane.focused = false
	m.agentPane.open = false
}

func (m *Model) cancelAgentRun() {
	if m.agentPane.cancel != nil {
		m.agentPane.cancel()
		m.agentPane.cancel = nil
	}
	if m.agentPane.running {
		m.agentPane.running = false
		m.agentPane.eventCh = nil
		m.agentPane.messages = append(m.agentPane.messages, agentMessage{
			kind: agentMsgSystem,
			text: "Cancelled",
		})
	}
}

func (m *Model) resetAgentConversation() {
	if m.agentPane.cancel != nil {
		m.agentPane.cancel()
		m.agentPane.cancel = nil
	}
	m.agentPane.running = false
	m.agentPane.eventCh = nil
	m.agentPane.conversationID = ""
	m.agentPane.messages = nil
	m.agentPane.scrollOffset = 0
	m.statusMsg = "Started new Antigravity conversation"
}

func (m Model) updateAgentPane(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlC:
		m.cancelAgentRun()
		return m, tea.Quit
	case tea.KeyEsc, tea.KeyTab:
		m.agentPane.focused = false
		return m, nil
	case tea.KeyCtrlN:
		m.resetAgentConversation()
		return m, nil
	case tea.KeyCtrlK:
		if m.agentPane.running {
			m.cancelAgentRun()
			m.statusMsg = "Cancelled Antigravity turn"
		}
		return m, nil
	case tea.KeyCtrlO:
		// Escape hatch: open full interactive agy TUI (resuming this conversation if active).
		if m.agentPane.running {
			m.statusMsg = "Wait for current turn or press Ctrl+K to cancel first"
			return m, nil
		}
		draft := strings.TrimSpace(string(m.agentPane.input))
		m.agentPane.input = nil
		m.agentPane.inputPos = 0
		return m.launchInteractiveAgent(draft, m.agentPane.conversationID)
	case tea.KeyUp:
		m.agentPane.scrollOffset++
		return m, nil
	case tea.KeyDown:
		if m.agentPane.scrollOffset > 0 {
			m.agentPane.scrollOffset--
		}
		return m, nil
	case tea.KeyPgUp:
		m.agentPane.scrollOffset += 6
		return m, nil
	case tea.KeyPgDown:
		m.agentPane.scrollOffset -= 6
		if m.agentPane.scrollOffset < 0 {
			m.agentPane.scrollOffset = 0
		}
		return m, nil
	case tea.KeyEnter:
		return m.submitAgentPaneInput()
	case tea.KeyLeft:
		if m.agentPane.inputPos > 0 {
			m.agentPane.inputPos--
		}
		return m, nil
	case tea.KeyRight:
		if m.agentPane.inputPos < len(m.agentPane.input) {
			m.agentPane.inputPos++
		}
		return m, nil
	case tea.KeyHome, tea.KeyCtrlA:
		m.agentPane.inputPos = 0
		return m, nil
	case tea.KeyEnd, tea.KeyCtrlE:
		m.agentPane.inputPos = len(m.agentPane.input)
		return m, nil
	case tea.KeyCtrlU:
		m.agentPane.input = m.agentPane.input[m.agentPane.inputPos:]
		m.agentPane.inputPos = 0
		return m, nil
	case tea.KeyBackspace:
		if m.agentPane.inputPos > 0 {
			m.agentPane.input = append(m.agentPane.input[:m.agentPane.inputPos-1], m.agentPane.input[m.agentPane.inputPos:]...)
			m.agentPane.inputPos--
		}
		return m, nil
	case tea.KeyDelete:
		if m.agentPane.inputPos < len(m.agentPane.input) {
			m.agentPane.input = append(m.agentPane.input[:m.agentPane.inputPos], m.agentPane.input[m.agentPane.inputPos+1:]...)
		}
		return m, nil
	case tea.KeySpace:
		m.insertAgentRunes([]rune{' '})
		return m, nil
	case tea.KeyRunes:
		m.insertAgentRunes(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m *Model) insertAgentRunes(rs []rune) {
	if len(rs) == 0 {
		return
	}
	updated := make([]rune, 0, len(m.agentPane.input)+len(rs))
	updated = append(updated, m.agentPane.input[:m.agentPane.inputPos]...)
	updated = append(updated, rs...)
	updated = append(updated, m.agentPane.input[m.agentPane.inputPos:]...)
	m.agentPane.input = updated
	m.agentPane.inputPos += len(rs)
}

func (m Model) submitAgentPaneInput() (tea.Model, tea.Cmd) {
	raw := strings.TrimSpace(string(m.agentPane.input))
	if raw == "" {
		return m, nil
	}
	if m.agentPane.running {
		m.statusMsg = "Agent is working (Ctrl+K to cancel)"
		return m, nil
	}
	if IsRemotePath(m.currentDir) {
		m.agentPane.messages = append(m.agentPane.messages, agentMessage{
			kind: agentMsgError,
			text: "Antigravity agent requires a local directory.",
		})
		return m, nil
	}

	resolveFn := m.resolveAgentBinFn
	if resolveFn == nil {
		resolveFn = ResolveAgentBinary
	}
	bin := resolveFn(m.config.AgentBin)
	if bin == "" {
		m.agentPane.messages = append(m.agentPane.messages, agentMessage{
			kind: agentMsgError,
			text: "Antigravity CLI (agy) not found in PATH or ~/.local/bin.",
		})
		return m, nil
	}

	marked := m.markedEntries()
	var focused *Entry
	if len(marked) == 0 && m.mode == modeCursor && m.cursor >= 0 && m.cursor < len(m.entries) {
		entry := m.entries[m.cursor]
		focused = &entry
	}

	otherDir := m.otherPaneLocalDir()
	fullPrompt := BuildAgentPrompt(raw, m.currentDir, otherDir, marked, focused)
	args := BuildAgentStreamArgs(m.config, m.currentDir, otherDir, m.agentPane.conversationID, fullPrompt)
	spec := AgentLaunchSpec{
		Binary: bin,
		Dir:    m.currentDir,
		Args:   args,
	}

	m.agentPane.input = nil
	m.agentPane.inputPos = 0
	m.agentPane.scrollOffset = 0
	m.agentPane.runID++
	runID := m.agentPane.runID
	m.agentPane.running = true
	m.agentPane.spinnerIdx = 0
	m.agentPane.messages = append(m.agentPane.messages, agentMessage{
		kind:  agentMsgUser,
		text:  raw,
		runID: runID,
	})

	ctx, cancel := context.WithCancel(context.Background())
	m.agentPane.cancel = cancel

	streamFn := m.streamAgentFn
	if streamFn == nil {
		streamFn = startAgentStream
	}
	ch := streamFn(ctx, runID, spec)
	m.agentPane.eventCh = ch

	return m, tea.Batch(waitAgentStreamCmd(ch), agentSpinnerTickCmd(runID))
}

func (m Model) handleAgentStreamEvent(msg agentStreamEventMsg) (tea.Model, tea.Cmd) {
	if msg.runID != m.agentPane.runID || !m.agentPane.running {
		return m, nil
	}

	ev := msg.event
	if ev.ConversationID != "" {
		m.agentPane.conversationID = ev.ConversationID
	}

	switch ev.Kind {
	case "tool_start":
		m.upsertToolMessage(msg.runID, ev.StepIndex, ev.ToolName, ev.ToolDetail, false, 0)

	case "tool_done":
		m.upsertToolMessage(msg.runID, ev.StepIndex, ev.ToolName, ev.ToolDetail, true, ev.DurationSeconds)
		// Refresh directory live as tools finish mutating files!
		m.refreshAfterAgentChange()

	case "text_delta":
		m.appendAssistantDelta(msg.runID, ev.StepIndex, ev.TextDelta)

	case "result":
		// If result carries a final response and no assistant text was streamed for this run, show it.
		if ev.Response != "" && !m.hasAssistantTextForRun(msg.runID) {
			m.agentPane.messages = append(m.agentPane.messages, agentMessage{
				kind:  agentMsgAssistant,
				text:  strings.TrimSpace(ev.Response),
				runID: msg.runID,
			})
		}
	}

	return m, waitAgentStreamCmd(m.agentPane.eventCh)
}

func (m Model) handleAgentStreamDone(msg agentStreamDoneMsg) (tea.Model, tea.Cmd) {
	if msg.runID != m.agentPane.runID {
		return m, nil
	}
	if m.agentPane.cancel != nil {
		m.agentPane.cancel()
		m.agentPane.cancel = nil
	}
	m.agentPane.running = false
	m.agentPane.eventCh = nil

	m.refreshAfterAgentChange()

	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		m.agentPane.messages = append(m.agentPane.messages, agentMessage{
			kind:  agentMsgError,
			text:  fmt.Sprintf("Error: %v", msg.err),
			runID: msg.runID,
		})
		m.errMsg = fmt.Sprintf("Antigravity error: %v", msg.err)
		return m, nil
	}

	if msg.err == nil {
		m.statusMsg = "Antigravity finished"
	}
	return m, nil
}

func (m Model) handleAgentSpinnerTick(msg agentSpinnerTickMsg) (tea.Model, tea.Cmd) {
	if !m.agentPane.running || msg.runID != m.agentPane.runID {
		return m, nil
	}
	m.agentPane.spinnerIdx = (m.agentPane.spinnerIdx + 1) % len(agentSpinnerFrames)
	return m, agentSpinnerTickCmd(msg.runID)
}

func (m *Model) upsertToolMessage(runID, stepIdx int, name, detail string, done bool, duration float64) {
	for i := len(m.agentPane.messages) - 1; i >= 0; i-- {
		msg := &m.agentPane.messages[i]
		if msg.kind == agentMsgTool && msg.runID == runID && msg.stepIndex == stepIdx {
			if name != "" {
				msg.toolName = name
			}
			if detail != "" {
				msg.toolDetail = detail
			}
			msg.toolDone = done
			msg.duration = duration
			return
		}
	}
	m.agentPane.messages = append(m.agentPane.messages, agentMessage{
		kind:       agentMsgTool,
		runID:      runID,
		stepIndex:  stepIdx,
		toolName:   name,
		toolDetail: detail,
		toolDone:   done,
		duration:   duration,
	})
}

func (m *Model) appendAssistantDelta(runID, stepIdx int, delta string) {
	if delta == "" {
		return
	}
	if n := len(m.agentPane.messages); n > 0 {
		last := &m.agentPane.messages[n-1]
		if last.kind == agentMsgAssistant && last.runID == runID && last.stepIndex == stepIdx {
			last.text += delta
			return
		}
	}
	m.agentPane.messages = append(m.agentPane.messages, agentMessage{
		kind:      agentMsgAssistant,
		text:      delta,
		runID:     runID,
		stepIndex: stepIdx,
	})
}

func (m Model) hasAssistantTextForRun(runID int) bool {
	for i := len(m.agentPane.messages) - 1; i >= 0; i-- {
		msg := m.agentPane.messages[i]
		if msg.runID != runID {
			break
		}
		if msg.kind == agentMsgAssistant && strings.TrimSpace(msg.text) != "" {
			return true
		}
	}
	return false
}

func simplifyAgentText(s string) string {
	return mdFileLinkRe.ReplaceAllString(s, "$1")
}

func wrapTextLines(text string, maxWidth int) []string {
	if maxWidth < 8 {
		maxWidth = 8
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	var out []string

	for _, raw := range rawLines {
		if raw == "" {
			out = append(out, "")
			continue
		}
		if runewidth.StringWidth(raw) <= maxWidth {
			out = append(out, raw)
			continue
		}

		// Word-wrap with hard-break fallback for very long tokens (e.g. file paths).
		words := strings.Fields(raw)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}

		cur := ""
		curW := 0
		for _, w := range words {
			ww := runewidth.StringWidth(w)
			if cur == "" {
				if ww <= maxWidth {
					cur = w
					curW = ww
				} else {
					chunks := hardWrapToken(w, maxWidth)
					out = append(out, chunks[:len(chunks)-1]...)
					cur = chunks[len(chunks)-1]
					curW = runewidth.StringWidth(cur)
				}
				continue
			}

			if curW+1+ww <= maxWidth {
				cur += " " + w
				curW += 1 + ww
			} else {
				out = append(out, cur)
				if ww <= maxWidth {
					cur = w
					curW = ww
				} else {
					chunks := hardWrapToken(w, maxWidth)
					out = append(out, chunks[:len(chunks)-1]...)
					cur = chunks[len(chunks)-1]
					curW = runewidth.StringWidth(cur)
				}
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}

	return out
}

func hardWrapToken(tok string, maxWidth int) []string {
	var chunks []string
	var b strings.Builder
	w := 0
	for _, r := range tok {
		rw := runewidth.RuneWidth(r)
		if w+rw > maxWidth && b.Len() > 0 {
			chunks = append(chunks, b.String())
			b.Reset()
			w = 0
		}
		b.WriteRune(r)
		w += rw
	}
	if b.Len() > 0 {
		chunks = append(chunks, b.String())
	}
	return chunks
}

func (m Model) renderAgentPane(width, height int) string {
	r := m.styles.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}

	innerW := width - 4 // border (2) + padding (2)
	if innerW < 16 {
		innerW = 16
	}
	if height < 10 {
		height = 10
	}

	// Header line inside pane
	var badge string
	if m.agentPane.running {
		spin := agentSpinnerFrames[m.agentPane.spinnerIdx%len(agentSpinnerFrames)]
		badge = m.styles.ActivePill.Render(spin + " RUNNING")
	} else {
		modeLabel := "YOLO"
		if mode := strings.TrimSpace(m.config.AgentMode); mode != "" && !strings.EqualFold(mode, "yolo") {
			modeLabel = strings.ToUpper(mode)
		}
		badge = m.styles.WarnPill.Render(modeLabel)
	}
	title := m.styles.AppTitle.Render("Antigravity")
	header := renderSplitLine(title, badge, innerW)
	sep := renderDivider(m.styles.Divider, innerW)

	// Build rendered transcript lines
	var transcript []string
	if len(m.agentPane.messages) == 0 {
		transcript = append(transcript,
			"",
			m.styles.Muted.Render("Ask Antigravity to manage files in"),
			m.styles.PathCurrent.Render(truncatePathLeft(shortenHomePath(m.currentDir), innerW)),
			"",
			m.styles.Muted.Render("Examples:"),
			m.styles.Muted.Render("• group screenshots by month"),
			m.styles.Muted.Render("• rename marked files to kebab-case"),
			m.styles.Muted.Render("• move PDFs to the other pane"),
		)
	} else {
		for idx, msg := range m.agentPane.messages {
			if idx > 0 && msg.kind == agentMsgUser {
				transcript = append(transcript, "")
			}
			switch msg.kind {
			case agentMsgUser:
				wrapped := wrapTextLines(msg.text, innerW-2)
				for i, line := range wrapped {
					prefix := "  "
					if i == 0 {
						prefix = m.styles.KeyBadge.Render("▸ ")
					}
					transcript = append(transcript, prefix+m.styles.PathCurrent.Render(line))
				}

			case agentMsgTool:
				label := msg.toolName
				if label == "" {
					label = "tool"
				}
				if msg.toolDetail != "" {
					label += ": " + msg.toolDetail
				}
				if msg.toolDone {
					dur := ""
					if msg.duration > 0 {
						dur = fmt.Sprintf(" (%.1fs)", msg.duration)
					}
					text := truncateToWidth(label, innerW-4-len(dur)) + dur
					transcript = append(transcript, m.styles.GitAdd.Render("  ✓ ")+m.styles.Muted.Render(text))
				} else {
					spin := agentSpinnerFrames[m.agentPane.spinnerIdx%len(agentSpinnerFrames)]
					text := truncateToWidth(label, innerW-4)
					transcript = append(transcript, m.styles.WarnPill.Render(" "+spin+" ")+" "+m.styles.Muted.Render(text))
				}

			case agentMsgAssistant:
				clean := strings.TrimRight(msg.text, "\n")
				rendered := renderMarkdownLines(clean, innerW, m.styles)
				transcript = append(transcript, rendered...)

			case agentMsgError:
				wrapped := wrapTextLines(msg.text, innerW)
				for _, line := range wrapped {
					transcript = append(transcript, m.styles.Error.Render(line))
				}

			case agentMsgSystem:
				transcript = append(transcript, m.styles.Muted.Render("· "+truncateToWidth(msg.text, innerW-2)))
			}
		}
	}

	// Available vertical lines for transcript:
	// total inner height = height - 2 (borders)
	// fixed chrome inside pane: header(1) + sep(1) + sep(1) + context(1) + input(1) = 5 lines
	innerH := height - 2
	if innerH < 7 {
		innerH = 7
	}
	viewH := innerH - 5
	if viewH < 2 {
		viewH = 2
	}

	// Apply scroll offset from bottom
	maxScroll := len(transcript) - viewH
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.agentPane.scrollOffset
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}

	end := len(transcript) - scroll
	start := end - viewH
	if start < 0 {
		start = 0
	}
	visible := make([]string, 0, viewH)
	visible = append(visible, transcript[start:end]...)
	for len(visible) < viewH {
		visible = append(visible, "")
	}

	// Context line above input
	ctxParts := []string{filepath.Base(m.currentDir)}
	if len(m.marked) > 0 {
		ctxParts = append(ctxParts, fmt.Sprintf("%d marked", len(m.marked)))
	} else if m.mode == modeCursor && m.cursor >= 0 && m.cursor < len(m.entries) {
		ctxParts = append(ctxParts, truncateToWidth(m.entries[m.cursor].Name, 16))
	}
	if other := m.otherPaneLocalDir(); other != "" {
		ctxParts = append(ctxParts, "+pane:"+filepath.Base(other))
	}
	if scroll > 0 {
		ctxParts = append(ctxParts, fmt.Sprintf("↑%d", scroll))
	}
	ctxLine := m.styles.Muted.Render(truncateToWidth(strings.Join(ctxParts, " · "), innerW))

	// Input line at bottom of pane
	var inputLine string
	promptPrefix := m.styles.KeyBadge.Render("> ")
	if !m.agentPane.focused {
		promptPrefix = m.styles.Muted.Render("> ")
	}
	if len(m.agentPane.input) == 0 {
		if m.agentPane.focused {
			ph := truncateToWidth("Ask Antigravity...", innerW-4)
			inputLine = promptPrefix + m.styles.CursorMarker.Render("▏") + m.styles.Muted.Render(ph)
		} else {
			ph := truncateToWidth("Press @ to chat...", innerW-3)
			inputLine = promptPrefix + m.styles.Muted.Render(ph)
		}
	} else {
		before := string(m.agentPane.input[:m.agentPane.inputPos])
		after := string(m.agentPane.input[m.agentPane.inputPos:])
		// Keep cursor visible horizontally if input exceeds innerW-3
		avail := innerW - 3
		if runewidth.StringWidth(before)+runewidth.StringWidth(after) > avail && avail > 4 {
			before = truncatePathLeft(before, avail-2)
			after = truncateToWidth(after, avail-runewidth.StringWidth(before))
		}
		if m.agentPane.focused {
			inputLine = promptPrefix + m.styles.File.Render(before) + m.styles.CursorMarker.Render("▏") + m.styles.File.Render(after)
		} else {
			inputLine = promptPrefix + m.styles.Muted.Render(truncateToWidth(before+after, avail))
		}
	}

	rows := make([]string, 0, innerH)
	rows = append(rows, header, sep)
	rows = append(rows, visible...)
	rows = append(rows, sep, ctxLine, inputLine)

	borderColor := lipgloss.Color("#44475A")
	if m.agentPane.focused {
		borderColor = lipgloss.Color("#4EC9B0")
	}

	box := r.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).
		Width(width - 2).
		Height(height - 2).
		Align(lipgloss.Left)

	return box.Render(strings.Join(rows, "\n"))
}

func (m Model) renderAgentSplitBody(totalWidth int) string {
	if totalWidth < 68 {
		// On narrow terminals, show agent pane when focused, otherwise file list.
		if m.agentPane.focused {
			paneH := m.maxEntryLines()
			if paneH < 14 {
				paneH = 14
			}
			return m.renderAgentPane(totalWidth, paneH)
		}
		return m.renderEntries(totalWidth)
	}

	gap := 2
	leftW := (totalWidth - gap) * 52 / 100
	rightW := totalWidth - leftW - gap
	if rightW < 34 {
		rightW = 34
		leftW = totalWidth - rightW - gap
	}

	paneH := m.maxEntryLines()
	if paneH > 26 {
		paneH = 26
	}
	if paneH < 14 {
		paneH = 14
	}

	left := m.renderEntries(leftW)
	right := m.renderAgentPane(rightW, paneH)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", gap), right)
}
