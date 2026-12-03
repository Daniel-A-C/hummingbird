package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	maxSpotlightResults = 150
	spotlightTimeout    = 2 * time.Second
)

var spotlightKindUTIs = map[string]string{
	"pdf":      "com.adobe.pdf",
	"image":    "public.image",
	"img":      "public.image",
	"photo":    "public.image",
	"folder":   "public.folder",
	"dir":      "public.folder",
	"audio":    "public.audio",
	"music":    "public.audio",
	"video":    "public.movie",
	"movie":    "public.movie",
	"text":     "public.plain-text",
	"code":     "public.source-code",
	"source":   "public.source-code",
	"archive":  "public.archive",
	"zip":      "public.zip-archive",
	"doc":      "com.microsoft.word.doc",
	"document": "public.composite-content",
	"app":      "com.apple.application-bundle",
}

// escapeMDQueryValue escapes backslashes and double quotes for Spotlight query predicates.
func escapeMDQueryValue(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// splitQueryTokens splits query by whitespace while keeping double-quoted phrases intact.
func splitQueryTokens(query string) []string {
	var tokens []string
	var cur strings.Builder
	inQuote := false

	for _, r := range query {
		switch {
		case r == '"':
			inQuote = !inQuote
		case (r == ' ' || r == '\t') && !inQuote:
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// BuildSpotlightArgs converts a user query (supporting kind:, tag:, name:, and free text)
// into mdfind command arguments. If scopeDir is non-empty, restricts search with -onlyin.
func BuildSpotlightArgs(query, scopeDir string) ([]string, bool) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, false
	}

	var args []string
	if strings.TrimSpace(scopeDir) != "" {
		args = append(args, "-onlyin", scopeDir)
	}

	tokens := splitQueryTokens(trimmed)
	if len(tokens) == 0 {
		return nil, false
	}

	hasStructured := false
	for _, tok := range tokens {
		lower := strings.ToLower(tok)
		if strings.HasPrefix(lower, "kind:") || strings.HasPrefix(lower, "tag:") || strings.HasPrefix(lower, "name:") {
			hasStructured = true
			break
		}
	}

	// Plain queries go straight to mdfind so Spotlight's native full-text index handles them directly.
	if !hasStructured {
		args = append(args, trimmed)
		return args, true
	}

	var predicates []string
	for _, tok := range tokens {
		lower := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(lower, "tag:"):
			val := strings.TrimSpace(tok[4:])
			if val == "" {
				continue
			}
			predicates = append(predicates, fmt.Sprintf(`kMDItemUserTags == "*%s*"cd`, escapeMDQueryValue(val)))

		case strings.HasPrefix(lower, "kind:"):
			val := strings.ToLower(strings.TrimSpace(tok[5:]))
			if val == "" {
				continue
			}
			if uti, ok := spotlightKindUTIs[val]; ok {
				predicates = append(predicates, fmt.Sprintf(`kMDItemContentTypeTree == "%s"`, uti))
			} else {
				predicates = append(predicates, fmt.Sprintf(`kMDItemKind == "*%s*"cd`, escapeMDQueryValue(val)))
			}

		case strings.HasPrefix(lower, "name:"):
			val := strings.TrimSpace(tok[5:])
			if val == "" {
				continue
			}
			predicates = append(predicates, fmt.Sprintf(`kMDItemFSName == "*%s*"cd`, escapeMDQueryValue(val)))

		default:
			esc := escapeMDQueryValue(tok)
			predicates = append(predicates, fmt.Sprintf(`(kMDItemFSName == "*%s*"cd || kMDItemTextContent == "*%s*"cd)`, esc, esc))
		}
	}

	if len(predicates) == 0 {
		return nil, false
	}
	args = append(args, strings.Join(predicates, " && "))
	return args, true
}

// SpotlightSearch runs macOS mdfind with a bounded timeout and returns matching files/dirs.
func SpotlightSearch(query, scopeDir string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = maxSpotlightResults
	}
	args, ok := BuildSpotlightArgs(query, scopeDir)
	if !ok {
		return nil, nil
	}

	mdfindPath, err := exec.LookPath("mdfind")
	if err != nil {
		return nil, fmt.Errorf("Spotlight (mdfind) is not available on this system")
	}

	ctx, cancel := context.WithTimeout(context.Background(), spotlightTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, mdfindPath, args...)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("Spotlight query timed out")
		}
		return nil, fmt.Errorf("mdfind failed: %v", err)
	}

	var results []SearchResult
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		p := strings.TrimSpace(scanner.Text())
		if p == "" {
			continue
		}
		info, statErr := os.Stat(p)
		if statErr != nil {
			continue
		}
		results = append(results, SearchResult{
			Path:    p,
			RelPath: shortenHomePath(p),
			IsDir:   info.IsDir(),
		})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}
