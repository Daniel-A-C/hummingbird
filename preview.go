package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

const (
	maxPreviewBytes = 16 * 1024
	maxPreviewLines = 40
)

// PreviewContent holds the rendered preview for the right-hand preview pane.
type PreviewContent struct {
	Title string
	Kind  string
	Lines []string
}

// GeneratePreview produces a structured preview for entry (directory, archive, image,
// syntax-highlighted code/text, or binary metadata).
func GeneratePreview(entry Entry, maxLines, maxWidth int) PreviewContent {
	if maxLines <= 0 {
		maxLines = 20
	}
	if maxWidth < 16 {
		maxWidth = 16
	}

	if entry.IsBrokenSymlink {
		target, _ := os.Readlink(entry.Path)
		return PreviewContent{
			Title: entry.Name,
			Kind:  "Broken Symlink",
			Lines: []string{
				"Target does not exist:",
				truncateToWidth(target, maxWidth),
			},
		}
	}

	if entry.IsDir {
		return previewDirectory(entry, maxLines, maxWidth)
	}

	if IsSupportedArchive(entry.Name) {
		return previewArchive(entry, maxLines, maxWidth)
	}

	if isImageExt(entry.Ext) {
		return previewImage(entry, maxWidth)
	}

	if IsPDFExt(entry.Ext) {
		return previewPDF(entry, maxWidth)
	}

	return previewTextOrBinary(entry, maxLines, maxWidth)
}

func previewDirectory(entry Entry, maxLines, maxWidth int) PreviewContent {
	children, err := ReadDirEntries(entry.Path, false)
	if err != nil {
		return PreviewContent{
			Title: entry.Name + "/",
			Kind:  "Directory",
			Lines: []string{fmt.Sprintf("Cannot read: %v", err)},
		}
	}
	SortEntries(children, sortName, false, true)

	if len(children) == 0 {
		return PreviewContent{
			Title: entry.Name + "/",
			Kind:  "Empty Directory",
			Lines: []string{"(empty)"},
		}
	}

	lines := make([]string, 0, min(len(children), maxLines)+1)
	limit := maxLines - 1
	if limit < 1 {
		limit = 1
	}
	for i, c := range children {
		if i >= limit {
			lines = append(lines, fmt.Sprintf("… +%d more", len(children)-i))
			break
		}
		lines = append(lines, truncateToWidth(c.DisplayName(), maxWidth))
	}

	return PreviewContent{
		Title: entry.Name + "/",
		Kind:  fmt.Sprintf("Directory (%d items)", len(children)),
		Lines: lines,
	}
}

func previewArchive(entry Entry, maxLines, maxWidth int) PreviewContent {
	names, total, err := listArchiveEntries(entry.Path, maxLines-1)
	if err != nil {
		return PreviewContent{
			Title: entry.Name,
			Kind:  "Archive",
			Lines: []string{fmt.Sprintf("Cannot inspect: %v", err)},
		}
	}

	lines := make([]string, 0, len(names)+1)
	for _, n := range names {
		lines = append(lines, truncateToWidth(n, maxWidth))
	}
	if total > len(names) {
		lines = append(lines, fmt.Sprintf("… +%d more entries", total-len(names)))
	}
	if len(lines) == 0 {
		lines = []string{"(empty archive)"}
	}

	return PreviewContent{
		Title: entry.Name,
		Kind:  fmt.Sprintf("Archive (%d entries)", total),
		Lines: lines,
	}
}

func listArchiveEntries(archivePath string, limit int) ([]string, int, error) {
	if limit < 1 {
		limit = 10
	}
	lower := strings.ToLower(archivePath)
	if strings.HasSuffix(lower, ".zip") {
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = zr.Close() }()
		total := len(zr.File)
		names := make([]string, 0, min(total, limit))
		for i, f := range zr.File {
			if i >= limit {
				break
			}
			names = append(names, f.Name)
		}
		return names, total, nil
	}

	in, err := os.Open(archivePath)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = in.Close() }()

	gr, err := gzip.NewReader(in)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = gr.Close() }()

	tr := tar.NewReader(gr)
	var names []string
	total := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return names, total, err
		}
		total++
		if len(names) < limit {
			names = append(names, hdr.Name)
		}
	}
	return names, total, nil
}

func isImageExt(ext string) bool {
	switch ext {
	case "png", "jpg", "jpeg", "gif", "webp", "svg", "heic", "heif", "bmp", "tiff", "tif", "ico":
		return true
	}
	return false
}

func previewPDF(entry Entry, maxWidth int) PreviewContent {
	lines := []string{
		fmt.Sprintf("Size: %s", FormatSize(entry.Size, false)),
		"",
		truncateToWidth("Press w for Quick Look", maxWidth),
	}
	return PreviewContent{
		Title: entry.Name,
		Kind:  "PDF Document",
		Lines: lines,
	}
}

func previewImage(entry Entry, maxWidth int) PreviewContent {
	lines := []string{
		fmt.Sprintf("Size: %s", FormatSize(entry.Size, false)),
	}
	if f, err := os.Open(entry.Path); err == nil {
		if cfg, format, decErr := image.DecodeConfig(f); decErr == nil {
			lines = append(lines,
				fmt.Sprintf("Format: %s", strings.ToUpper(format)),
				fmt.Sprintf("Dimensions: %d × %d px", cfg.Width, cfg.Height),
			)
		}
		_ = f.Close()
	}
	lines = append(lines, "", truncateToWidth("Press w for Quick Look", maxWidth))
	return PreviewContent{
		Title: entry.Name,
		Kind:  "Image",
		Lines: lines,
	}
}

func previewTextOrBinary(entry Entry, maxLines, maxWidth int) PreviewContent {
	f, err := os.Open(entry.Path)
	if err != nil {
		return PreviewContent{
			Title: entry.Name,
			Kind:  "File",
			Lines: []string{fmt.Sprintf("Cannot read: %v", err)},
		}
	}
	defer func() { _ = f.Close() }()

	buf := make([]byte, maxPreviewBytes)
	n, readErr := f.Read(buf)
	if readErr != nil && readErr != io.EOF {
		return PreviewContent{
			Title: entry.Name,
			Kind:  "File",
			Lines: []string{fmt.Sprintf("Cannot read: %v", readErr)},
		}
	}
	data := buf[:n]

	if len(data) == 0 {
		return PreviewContent{
			Title: entry.Name,
			Kind:  "Empty File",
			Lines: []string{"(empty file)"},
		}
	}

	if isBinaryData(data) {
		return PreviewContent{
			Title: entry.Name,
			Kind:  "Binary File",
			Lines: []string{
				fmt.Sprintf("Size: %s", FormatSize(entry.Size, false)),
				"",
				truncateToWidth("Binary content", maxWidth),
				truncateToWidth("Press w for Quick Look", maxWidth),
			},
		}
	}

	// Trim to maxLines before highlighting for speed.
	rawLines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(rawLines) > maxLines {
		rawLines = rawLines[:maxLines]
	}
	trimmed := make([]string, len(rawLines))
	for i, l := range rawLines {
		l = strings.ReplaceAll(l, "\t", "  ")
		trimmed[i] = truncateToWidth(l, maxWidth)
	}
	snippet := strings.Join(trimmed, "\n")

	highlighted := highlightCode(entry.Name, snippet)
	outLines := strings.Split(highlighted, "\n")
	if len(outLines) > maxLines {
		outLines = outLines[:maxLines]
	}

	kind := "Text"
	if entry.Ext != "" {
		kind = strings.ToUpper(entry.Ext) + " File"
	}
	return PreviewContent{
		Title: entry.Name,
		Kind:  kind,
		Lines: outLines,
	}
}

func highlightCode(filename, code string) string {
	lexer := lexers.Match(filename)
	if lexer == nil {
		return code
	}
	style := styles.Get("dracula")
	if style == nil {
		style = styles.Fallback
	}
	formatter := formatters.Get("terminal256")
	if formatter == nil {
		return code
	}
	iter, err := lexer.Tokenise(nil, code)
	if err != nil {
		return code
	}
	var out bytes.Buffer
	if err := formatter.Format(&out, style, iter); err != nil {
		return code
	}
	return strings.TrimRight(out.String(), "\n")
}

// LoadGitStatus returns a map of entry basename -> compact 1-char git status badge
// for files and directories inside dir. Returns nil if dir is not in a git repo.
func LoadGitStatus(dir string) map[string]string {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(ctx, gitPath, "-C", dir, "status", "--porcelain", "--untracked-files=normal", ".")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}

	// Determine repo root so we can map repo-relative paths back to dir-relative names.
	rootCmd := exec.CommandContext(ctx, gitPath, "-C", dir, "rev-parse", "--show-toplevel")
	rootOut, err := rootCmd.Output()
	if err != nil {
		return nil
	}
	repoRoot := strings.TrimSpace(string(rootOut))
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}

	badges := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 4 {
			continue
		}
		xy := line[:2]
		rawPath := strings.TrimSpace(line[3:])
		if idx := strings.Index(rawPath, " -> "); idx >= 0 {
			rawPath = rawPath[idx+4:]
		}
		rawPath = strings.Trim(rawPath, `"`)
		full := filepath.Join(repoRoot, filepath.FromSlash(rawPath))
		rel, err := filepath.Rel(absDir, full)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		top := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
		badge := compactGitBadge(xy)
		if badge != "" {
			if existing, ok := badges[top]; !ok || existing == "?" {
				badges[top] = badge
			}
		}
	}
	return badges
}

func compactGitBadge(xy string) string {
	switch {
	case xy == "??":
		return "?"
	case strings.Contains(xy, "U"):
		return "!"
	case strings.Contains(xy, "D"):
		return "D"
	case strings.Contains(xy, "A"):
		return "A"
	case strings.Contains(xy, "R"):
		return "R"
	case strings.Contains(xy, "M"):
		return "M"
	default:
		return ""
	}
}

// LaunchQuickLook opens macOS native Quick Look (qlmanage -p) non-blockingly.
func LaunchQuickLook(path string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("Quick Look is only available on macOS")
	}
	qlPath, err := exec.LookPath("qlmanage")
	if err != nil {
		return fmt.Errorf("qlmanage not found")
	}
	cmd := exec.Command(qlPath, "-p", path)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}

// CalcDirSize walks dir to compute total size in bytes and file count (bounded for safety).
func CalcDirSize(dir string) (totalBytes int64, fileCount int) {
	const maxVisited = 25000
	visited := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		visited++
		if visited > maxVisited {
			return fs.SkipAll
		}
		if !d.IsDir() {
			if info, infoErr := d.Info(); infoErr == nil {
				totalBytes += info.Size()
				fileCount++
			}
		}
		return nil
	})
	return totalBytes, fileCount
}

// ReadMacOSTags reads macOS Finder tags via mdls (returns nil on non-macOS or if untagged).
func ReadMacOSTags(path string) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	mdlsPath, err := exec.LookPath("mdls")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, mdlsPath, "-raw", "-name", "kMDItemUserTags", path).Output()
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" || raw == "(null)" {
		return nil
	}
	raw = strings.TrimPrefix(raw, "(")
	raw = strings.TrimSuffix(raw, ")")
	var tags []string
	for _, part := range strings.Split(raw, ",") {
		t := strings.Trim(strings.TrimSpace(part), `"`)
		if t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}
