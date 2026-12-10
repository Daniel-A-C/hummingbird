package main

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"

	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type mdSpanKind int

const (
	mdSpanPlain mdSpanKind = iota
	mdSpanBold
	mdSpanItalic
	mdSpanBoldItalic
	mdSpanCode
	mdSpanLink
	mdSpanStrike
)

type mdSpan struct {
	text string
	kind mdSpanKind
}

var (
	orderedListRe = regexp.MustCompile(`^(\s*)(\d+)\.\s+(.*)$`)
	unorderedRe   = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	tableSepRe    = regexp.MustCompile(`^\s*\|?(\s*:?-+:?\s*\|)+\s*:?-+:?\s*\|?\s*$`)
)

// renderMarkdownLines renders Markdown into width-constrained, Lip Gloss styled lines
// tailored for Hummingbird's Antigravity side pane. Safe for partial streaming input.
func renderMarkdownLines(md string, width int, s Styles) []string {
	if width < 10 {
		width = 10
	}
	md = strings.ReplaceAll(md, "\r\n", "\n")
	rawLines := strings.Split(md, "\n")

	r := s.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}

	h1Style := r.NewStyle().Bold(true).Foreground(lipgloss.Color("#4EC9B0"))
	h2Style := r.NewStyle().Bold(true).Foreground(lipgloss.Color("#4EC9B0"))
	h3Style := r.NewStyle().Bold(true).Foreground(lipgloss.Color("#BD93F9"))
	quoteStyle := r.NewStyle().Italic(true).Foreground(lipgloss.Color("#8E95B4"))
	codeBlockStyle := r.NewStyle().Foreground(lipgloss.Color("#8BE9FD"))

	var out []string
	inCode := false
	codeLang := ""
	var codeLines []string

	flushCodeBlock := func() {
		if len(codeLines) == 0 {
			return
		}
		bar := s.Divider.Render("│ ")
		codeW := width - 2
		if codeW < 8 {
			codeW = 8
		}
		rawCode := strings.Join(codeLines, "\n")
		highlighted := highlightMarkdownCode(rawCode, codeLang)
		if highlighted != "" {
			for _, hl := range strings.Split(highlighted, "\n") {
				out = append(out, bar+hl)
			}
		} else {
			for _, cl := range codeLines {
				for _, wl := range wrapTextLines(cl, codeW) {
					out = append(out, bar+codeBlockStyle.Render(wl))
				}
			}
		}
		codeLines = nil
	}

	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)

		// Fenced code blocks (``` or ~~~)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if !inCode {
				inCode = true
				fence := trimmed[:3]
				codeLang = strings.TrimSpace(strings.TrimPrefix(trimmed, fence))
				if codeLang != "" {
					label := "─ " + codeLang + " "
					rem := width - runewidth.StringWidth(label)
					if rem < 2 {
						rem = 2
					}
					out = append(out, s.Muted.Render(label+strings.Repeat("─", rem)))
				}
			} else {
				flushCodeBlock()
				inCode = false
				codeLang = ""
			}
			continue
		}

		if inCode {
			codeLines = append(codeLines, raw)
			continue
		}

		// Blank line
		if trimmed == "" {
			out = append(out, "")
			continue
		}

		// Horizontal rule
		if isHorizontalRule(trimmed) {
			out = append(out, renderDivider(s.Divider, width))
			continue
		}

		// Headings (# .. ######)
		if level, headingText, ok := parseHeading(trimmed); ok {
			st := h3Style
			if level == 1 {
				st = h1Style
			} else if level == 2 {
				st = h2Style
			}
			spans := parseInlineMarkdown(headingText)
			lines := renderWrappedSpans(spans, width, st, s)
			out = append(out, lines...)
			continue
		}

		// Blockquote (> ...)
		if strings.HasPrefix(trimmed, ">") {
			body := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			bar := s.KeyBadge.Render("│ ")
			spans := parseInlineMarkdown(body)
			for _, line := range renderWrappedSpans(spans, width-2, quoteStyle, s) {
				out = append(out, bar+line)
			}
			continue
		}

		// Markdown table separator
		if tableSepRe.MatchString(trimmed) {
			out = append(out, renderDivider(s.Divider, width))
			continue
		}

		// Markdown table row
		if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") && strings.Count(trimmed, "|") >= 2 {
			cells := strings.Split(strings.Trim(trimmed, "|"), "|")
			styledCells := make([]string, 0, len(cells))
			for _, c := range cells {
				c = strings.TrimSpace(c)
				spans := parseInlineMarkdown(c)
				styledCells = append(styledCells, renderSpansSingleLine(spans, s.File, s))
			}
			row := strings.Join(styledCells, s.Divider.Render(" │ "))
			out = append(out, row)
			continue
		}

		// Unordered list (- / * / +)
		if m := unorderedRe.FindStringSubmatch(raw); m != nil {
			indentSpaces := len(m[1])
			indentCols := (indentSpaces / 2) * 2
			if indentCols > 6 {
				indentCols = 6
			}
			indent := strings.Repeat(" ", indentCols)
			bullet := indent + s.KeyBadge.Render("• ")
			contIndent := strings.Repeat(" ", indentCols+2)
			avail := width - (indentCols + 2)
			if avail < 8 {
				avail = 8
			}
			spans := parseInlineMarkdown(m[2])
			wrapped := renderWrappedSpans(spans, avail, s.File, s)
			for i, wl := range wrapped {
				if i == 0 {
					out = append(out, bullet+wl)
				} else {
					out = append(out, contIndent+wl)
				}
			}
			continue
		}

		// Ordered list (1. 2. ...)
		if m := orderedListRe.FindStringSubmatch(raw); m != nil {
			indentSpaces := len(m[1])
			indentCols := (indentSpaces / 2) * 2
			if indentCols > 6 {
				indentCols = 6
			}
			indent := strings.Repeat(" ", indentCols)
			numStr := m[2] + ". "
			prefix := indent + s.KeyBadge.Render(numStr)
			contW := indentCols + len(numStr)
			contIndent := strings.Repeat(" ", contW)
			avail := width - contW
			if avail < 8 {
				avail = 8
			}
			spans := parseInlineMarkdown(m[3])
			wrapped := renderWrappedSpans(spans, avail, s.File, s)
			for i, wl := range wrapped {
				if i == 0 {
					out = append(out, prefix+wl)
				} else {
					out = append(out, contIndent+wl)
				}
			}
			continue
		}

		// Regular paragraph line
		spans := parseInlineMarkdown(raw)
		out = append(out, renderWrappedSpans(spans, width, s.File, s)...)
	}

	// Flush any unclosed fenced code block (common mid-stream)
	if inCode {
		flushCodeBlock()
	}

	return out
}

func highlightMarkdownCode(code, lang string) string {
	if lang == "" {
		return ""
	}
	lexer := lexers.Get(lang)
	if lexer == nil {
		return ""
	}
	style := styles.Get("dracula")
	if style == nil {
		style = styles.Fallback
	}
	formatter := formatters.Get("terminal256")
	if formatter == nil {
		return ""
	}
	iter, err := lexer.Tokenise(nil, code)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	if err := formatter.Format(&buf, style, iter); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

func isHorizontalRule(s string) bool {
	if len(s) < 3 {
		return false
	}
	var ch rune
	count := 0
	for _, r := range s {
		if r == ' ' || r == '\t' {
			continue
		}
		if r != '-' && r != '*' && r != '_' {
			return false
		}
		if ch == 0 {
			ch = r
		} else if r != ch {
			return false
		}
		count++
	}
	return count >= 3
}

func parseHeading(s string) (int, string, bool) {
	level := 0
	for level < len(s) && s[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(s) || s[level] != ' ' {
		return 0, "", false
	}
	return level, strings.TrimSpace(s[level+1:]), true
}

// parseInlineMarkdown tokenizes inline Markdown (links, inline code, bold, italic,
// strikethrough) into styled spans. Unclosed delimiters fall back to plain text.
func parseInlineMarkdown(text string) []mdSpan {
	var spans []mdSpan
	var plain strings.Builder

	flushPlain := func() {
		if plain.Len() > 0 {
			spans = append(spans, mdSpan{text: plain.String(), kind: mdSpanPlain})
			plain.Reset()
		}
	}

	n := len(text)
	i := 0
	for i < n {
		// Escaped punctuation: \* \` \[ etc.
		if text[i] == '\\' && i+1 < n && isEscapableMD(text[i+1]) {
			plain.WriteByte(text[i+1])
			i += 2
			continue
		}

		// Inline code: `...`
		if text[i] == '`' {
			if end := strings.IndexByte(text[i+1:], '`'); end >= 0 {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+1 : i+1+end], kind: mdSpanCode})
				i = i + 2 + end
				continue
			}
		}

		// Markdown link: [label](url)
		if text[i] == '[' {
			if closeBracket := strings.IndexByte(text[i+1:], ']'); closeBracket >= 0 {
				afterBracket := i + 1 + closeBracket + 1
				if afterBracket < n && text[afterBracket] == '(' {
					if closeParen := strings.IndexByte(text[afterBracket+1:], ')'); closeParen >= 0 {
						label := text[i+1 : i+1+closeBracket]
						flushPlain()
						spans = append(spans, mdSpan{text: label, kind: mdSpanLink})
						i = afterBracket + 1 + closeParen + 1
						continue
					}
				}
			}
		}

		// Bold+Italic: ***...***
		if strings.HasPrefix(text[i:], "***") {
			if end := strings.Index(text[i+3:], "***"); end > 0 {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+3 : i+3+end], kind: mdSpanBoldItalic})
				i = i + 6 + end
				continue
			}
		}

		// Bold: **...** or __...__
		if strings.HasPrefix(text[i:], "**") {
			if end := strings.Index(text[i+2:], "**"); end > 0 {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+2 : i+2+end], kind: mdSpanBold})
				i = i + 4 + end
				continue
			}
		}
		if strings.HasPrefix(text[i:], "__") && isWordBoundaryBefore(text, i) {
			if end := strings.Index(text[i+2:], "__"); end > 0 {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+2 : i+2+end], kind: mdSpanBold})
				i = i + 4 + end
				continue
			}
		}

		// Strikethrough: ~~...~~
		if strings.HasPrefix(text[i:], "~~") {
			if end := strings.Index(text[i+2:], "~~"); end > 0 {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+2 : i+2+end], kind: mdSpanStrike})
				i = i + 4 + end
				continue
			}
		}

		// Italic: *...* (not followed by space)
		if text[i] == '*' && i+1 < n && text[i+1] != ' ' && text[i+1] != '*' {
			if end := strings.IndexByte(text[i+1:], '*'); end > 0 && text[i+end] != ' ' {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+1 : i+1+end], kind: mdSpanItalic})
				i = i + 2 + end
				continue
			}
		}

		// Italic: _..._ (word-boundary aware so snake_case_identifiers stay intact)
		if text[i] == '_' && i+1 < n && text[i+1] != ' ' && text[i+1] != '_' && isWordBoundaryBefore(text, i) {
			if end := strings.IndexByte(text[i+1:], '_'); end > 0 && text[i+end] != ' ' && isWordBoundaryAfter(text, i+1+end+1) {
				flushPlain()
				spans = append(spans, mdSpan{text: text[i+1 : i+1+end], kind: mdSpanItalic})
				i = i + 2 + end
				continue
			}
		}

		plain.WriteByte(text[i])
		i++
	}
	flushPlain()
	return spans
}

func isEscapableMD(b byte) bool {
	switch b {
	case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '~':
		return true
	}
	return false
}

func isWordBoundaryBefore(s string, idx int) bool {
	if idx <= 0 {
		return true
	}
	r := rune(s[idx-1])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func isWordBoundaryAfter(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	r := rune(s[idx])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func styleForSpan(kind mdSpanKind, base lipgloss.Style, s Styles) lipgloss.Style {
	r := s.Renderer
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	switch kind {
	case mdSpanBold:
		return base.Copy().Bold(true).Foreground(lipgloss.Color("#F8F8F2"))
	case mdSpanItalic:
		return base.Copy().Italic(true)
	case mdSpanBoldItalic:
		return base.Copy().Bold(true).Italic(true).Foreground(lipgloss.Color("#F8F8F2"))
	case mdSpanCode:
		return r.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Background(lipgloss.Color("#2D3047"))
	case mdSpanLink:
		return r.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Underline(true)
	case mdSpanStrike:
		return s.Muted.Copy().Strikethrough(true)
	default:
		return base
	}
}

func renderSpansSingleLine(spans []mdSpan, base lipgloss.Style, s Styles) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(styleForSpan(sp.kind, base, s).Render(sp.text))
	}
	return b.String()
}

type styledToken struct {
	text    string
	isSpace bool
	kind    mdSpanKind
}

func tokenizeSpans(spans []mdSpan) []styledToken {
	var tokens []styledToken
	for _, sp := range spans {
		if sp.text == "" {
			continue
		}
		var cur strings.Builder
		curSpace := false
		started := false
		for _, r := range sp.text {
			isSp := r == ' ' || r == '\t'
			if !started {
				curSpace = isSp
				started = true
			} else if isSp != curSpace {
				tokens = append(tokens, styledToken{text: cur.String(), isSpace: curSpace, kind: sp.kind})
				cur.Reset()
				curSpace = isSp
			}
			if isSp {
				cur.WriteRune(' ')
			} else {
				cur.WriteRune(r)
			}
		}
		if cur.Len() > 0 {
			tokens = append(tokens, styledToken{text: cur.String(), isSpace: curSpace, kind: sp.kind})
		}
	}
	return tokens
}

// renderWrappedSpans wraps styled spans to maxWidth visual columns without ever
// splitting ANSI escape sequences.
func renderWrappedSpans(spans []mdSpan, maxWidth int, base lipgloss.Style, s Styles) []string {
	if maxWidth < 8 {
		maxWidth = 8
	}
	tokens := tokenizeSpans(spans)
	if len(tokens) == 0 {
		return []string{""}
	}

	var lines []string
	var lineBuf strings.Builder
	lineW := 0

	flushLine := func() {
		lines = append(lines, lineBuf.String())
		lineBuf.Reset()
		lineW = 0
	}

	for _, tok := range tokens {
		tw := runewidth.StringWidth(tok.text)
		if tok.isSpace {
			if lineW == 0 {
				continue
			}
			if lineW+tw <= maxWidth {
				lineBuf.WriteString(styleForSpan(tok.kind, base, s).Render(tok.text))
				lineW += tw
			}
			continue
		}

		if lineW > 0 && lineW+tw > maxWidth {
			flushLine()
		}

		if tw <= maxWidth {
			lineBuf.WriteString(styleForSpan(tok.kind, base, s).Render(tok.text))
			lineW += tw
			continue
		}

		// Hard-wrap a single long token (e.g., long path or URL)
		chunks := hardWrapToken(tok.text, maxWidth)
		for ci, ch := range chunks {
			if ci > 0 {
				flushLine()
			}
			lineBuf.WriteString(styleForSpan(tok.kind, base, s).Render(ch))
			lineW = runewidth.StringWidth(ch)
		}
	}

	if lineW > 0 || len(lines) == 0 {
		flushLine()
	}
	return lines
}
