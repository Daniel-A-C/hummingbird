package main

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	maxWalkFiles   = 10000
	maxGrepResults = 200
)

// SearchResult represents a single match in fuzzy file search or content grep.
type SearchResult struct {
	Path    string
	RelPath string
	IsDir   bool
	Line    int    // 1-based line number for grep results (0 for file search)
	Snippet string // matching line text for grep results
	Score   int
}

// FuzzyMatch performs case-insensitive subsequence matching of query against text,
// returning (matched, score) where higher scores indicate better matches
// (exact prefix, word-boundary hits, and consecutive character runs score higher).
func FuzzyMatch(query, text string) (bool, int) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true, 0
	}
	t := strings.ToLower(text)
	if t == q {
		return true, 1000
	}

	qRunes := []rune(q)
	tRunes := []rune(t)

	qi := 0
	score := 0
	consecutive := 0

	for ti := 0; ti < len(tRunes) && qi < len(qRunes); ti++ {
		if tRunes[ti] == qRunes[qi] {
			score += 10
			if consecutive > 0 {
				score += 8 * consecutive
			}
			if ti == 0 {
				score += 25
			} else {
				prev := tRunes[ti-1]
				if prev == '/' || prev == '_' || prev == '-' || prev == '.' || prev == ' ' {
					score += 18
				}
			}
			consecutive++
			qi++
		} else {
			consecutive = 0
		}
	}

	if qi < len(qRunes) {
		return false, 0
	}

	// Prefer shorter paths on ties.
	score -= len(tRunes)
	if strings.HasPrefix(t, q) {
		score += 50
	}
	return true, score
}

// FilterEntries filters entries by query using FuzzyMatch, sorting matches by score
// while preserving original order when query is empty.
func FilterEntries(entries []Entry, query string) []Entry {
	q := strings.TrimSpace(query)
	if q == "" {
		out := make([]Entry, len(entries))
		copy(out, entries)
		return out
	}

	type scored struct {
		entry Entry
		score int
	}
	matches := make([]scored, 0, len(entries))
	for _, e := range entries {
		if ok, sc := FuzzyMatch(q, e.Name); ok {
			matches = append(matches, scored{entry: e, score: sc})
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})

	out := make([]Entry, len(matches))
	for i, m := range matches {
		out[i] = m.entry
	}
	return out
}

type ignoreRule struct {
	pattern string
	dirOnly bool
	negate  bool
}

func loadGitignore(dir string) []ignoreRule {
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		return nil
	}
	var rules []ignoreRule
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule := ignoreRule{}
		if strings.HasPrefix(line, "!") {
			rule.negate = true
			line = strings.TrimPrefix(line, "!")
		}
		if strings.HasSuffix(line, "/") {
			rule.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			continue
		}
		rule.pattern = line
		rules = append(rules, rule)
	}
	return rules
}

func isIgnored(relSlash, baseName string, isDir bool, rules []ignoreRule) bool {
	ignored := false
	for _, r := range rules {
		if r.dirOnly && !isDir {
			continue
		}
		matched := false
		if strings.Contains(r.pattern, "/") {
			if ok, _ := filepath.Match(r.pattern, relSlash); ok {
				matched = true
			}
		} else {
			if ok, _ := filepath.Match(r.pattern, baseName); ok {
				matched = true
			}
		}
		if matched {
			ignored = !r.negate
		}
	}
	return ignored
}

// WalkFiles recursively collects files and directories under root for fuzzy search.
func WalkFiles(root string, respectGitignore bool, showHidden bool, limit int) []SearchResult {
	if limit <= 0 {
		limit = maxWalkFiles
	}
	var rootRules []ignoreRule
	if respectGitignore {
		rootRules = loadGitignore(root)
	}

	results := make([]SearchResult, 0, 128)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		name := d.Name()
		isDir := d.IsDir()

		// Always skip .git internals for speed.
		if isDir && name == ".git" {
			return filepath.SkipDir
		}

		if !showHidden && strings.HasPrefix(name, ".") {
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}

		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)

		if respectGitignore && isIgnored(relSlash, name, isDir, rootRules) {
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}

		results = append(results, SearchResult{
			Path:    path,
			RelPath: relSlash,
			IsDir:   isDir,
		})
		if len(results) >= limit {
			return fs.SkipAll
		}
		return nil
	})

	return results
}

// RankFuzzyResults filters and ranks pre-walked files against query.
func RankFuzzyResults(all []SearchResult, query string, maxResults int) []SearchResult {
	if maxResults <= 0 {
		maxResults = 100
	}
	q := strings.TrimSpace(query)
	if q == "" {
		if len(all) > maxResults {
			return all[:maxResults]
		}
		return all
	}

	matches := make([]SearchResult, 0, 64)
	for _, r := range all {
		if ok, sc := FuzzyMatch(q, r.RelPath); ok {
			// Boost matches against the basename itself.
			if okBase, scBase := FuzzyMatch(q, filepath.Base(r.RelPath)); okBase && scBase+20 > sc {
				sc = scBase + 20
			}
			r.Score = sc
			matches = append(matches, r)
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].Score > matches[j].Score
	})
	if len(matches) > maxResults {
		matches = matches[:maxResults]
	}
	return matches
}

// GrepFiles searches file contents under root for query, using ripgrep (rg) if
// available and falling back to a pure-Go scanner otherwise.
func GrepFiles(root, query string, respectGitignore, showHidden bool, limit int) []SearchResult {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if limit <= 0 {
		limit = maxGrepResults
	}

	if rgPath, err := exec.LookPath("rg"); err == nil {
		if res, ok := grepWithRipgrep(rgPath, root, q, respectGitignore, showHidden, limit); ok {
			return res
		}
	}
	return grepPureGo(root, q, respectGitignore, showHidden, limit)
}

func grepWithRipgrep(rgPath, root, query string, respectGitignore, showHidden bool, limit int) ([]SearchResult, bool) {
	args := []string{
		"--vimgrep",
		"--no-heading",
		"--color=never",
		"--smart-case",
		"--fixed-strings",
		"--max-filesize=2M",
	}
	if !respectGitignore {
		args = append(args, "--no-ignore")
	}
	if showHidden {
		args = append(args, "--hidden", "--glob=!.git/*")
	}
	args = append(args, "--", query, root)

	cmd := exec.Command(rgPath, args...)
	out, err := cmd.Output()
	if err != nil {
		// Exit code 1 means no matches (normal).
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, true
		}
		return nil, false
	}

	var results []SearchResult
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		// Format: path:line:col:text
		parts := strings.SplitN(line, ":", 4)
		if len(parts) < 4 {
			continue
		}
		lineNum, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		fullPath := parts[0]
		rel, relErr := filepath.Rel(root, fullPath)
		if relErr != nil {
			rel = fullPath
		}
		results = append(results, SearchResult{
			Path:    fullPath,
			RelPath: filepath.ToSlash(rel),
			Line:    lineNum,
			Snippet: strings.TrimSpace(parts[3]),
		})
		if len(results) >= limit {
			break
		}
	}
	return results, true
}

func grepPureGo(root, query string, respectGitignore, showHidden bool, limit int) []SearchResult {
	lowerQ := strings.ToLower(query)
	files := WalkFiles(root, respectGitignore, showHidden, maxWalkFiles)
	var results []SearchResult

	for _, f := range files {
		if f.IsDir {
			continue
		}
		info, err := os.Stat(f.Path)
		if err != nil || info.Size() > 2*1024*1024 {
			continue
		}
		data, err := os.ReadFile(f.Path)
		if err != nil || isBinaryData(data) {
			continue
		}

		scanner := bufio.NewScanner(bytes.NewReader(data))
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			text := scanner.Text()
			if strings.Contains(strings.ToLower(text), lowerQ) {
				results = append(results, SearchResult{
					Path:    f.Path,
					RelPath: f.RelPath,
					Line:    lineNum,
					Snippet: strings.TrimSpace(text),
				})
				if len(results) >= limit {
					return results
				}
			}
		}
	}
	return results
}

func isBinaryData(data []byte) bool {
	checkLen := len(data)
	if checkLen > 8000 {
		checkLen = 8000
	}
	return bytes.IndexByte(data[:checkLen], 0) >= 0
}
