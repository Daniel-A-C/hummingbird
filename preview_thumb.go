package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// TermImageProtocol identifies how inline thumbnails are rendered in the preview pane.
type TermImageProtocol int

const (
	imgProtoNone TermImageProtocol = iota
	imgProtoKitty
	imgProtoITerm2
	imgProtoHalfBlock
)

func (p TermImageProtocol) Label() string {
	switch p {
	case imgProtoKitty:
		return "Kitty"
	case imgProtoITerm2:
		return "iTerm2"
	case imgProtoHalfBlock:
		return "Blocks"
	default:
		return "None"
	}
}

// DetectImageProtocol inspects environment variables to choose the best inline image protocol.
func DetectImageProtocol() TermImageProtocol {
	return DetectImageProtocolFromEnv(os.Getenv)
}

// DetectImageProtocolFromEnv is a testable helper that selects an image protocol from env vars.
func DetectImageProtocolFromEnv(getenv func(string) string) TermImageProtocol {
	switch strings.ToLower(strings.TrimSpace(getenv("HUMMINGBIRD_IMAGE_PROTOCOL"))) {
	case "kitty":
		return imgProtoKitty
	case "iterm2", "iterm":
		return imgProtoITerm2
	case "blocks", "halfblock", "ansi":
		return imgProtoHalfBlock
	case "none", "off":
		return imgProtoNone
	}

	term := strings.ToLower(getenv("TERM"))
	termProg := strings.ToLower(getenv("TERM_PROGRAM"))

	if getenv("KITTY_WINDOW_ID") != "" || strings.Contains(term, "kitty") || strings.Contains(term, "ghostty") || termProg == "ghostty" {
		return imgProtoKitty
	}
	if getenv("ITERM_SESSION_ID") != "" ||
		termProg == "iterm.app" ||
		termProg == "wezterm" ||
		termProg == "warpterminal" ||
		getenv("KONSOLE_VERSION") != "" {
		return imgProtoITerm2
	}
	return imgProtoHalfBlock
}

// IsPDFExt reports whether ext is a PDF extension.
func IsPDFExt(ext string) bool {
	return strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(ext), "."), "pdf")
}

// IsThumbnailCandidate reports whether entry can render a visual image/PDF thumbnail.
func IsThumbnailCandidate(entry Entry) bool {
	if entry.IsDir || entry.IsBrokenSymlink || entry.IsCloudOnly || entry.Path == "" || IsRemotePath(entry.Path) {
		return false
	}
	return isImageExt(entry.Ext) || IsPDFExt(entry.Ext)
}

// KittyClearSequence returns the Kitty Graphics APC command that clears displayed images.
func KittyClearSequence() string {
	return "\x1b_Ga=d,d=A,q=2\x1b\\"
}

// EncodeKittyGraphics encodes PNG bytes into chunked Kitty Graphics Protocol escape sequences.
// Uses C=1 (do not move cursor) and q=2 (suppress responses) so TUI borders stay aligned.
func EncodeKittyGraphics(pngData []byte, cols, rows int) string {
	if len(pngData) == 0 || cols <= 0 || rows <= 0 {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString(pngData)
	const chunkSize = 4096

	var b strings.Builder
	b.WriteString(KittyClearSequence())
	for i := 0; i < len(encoded); i += chunkSize {
		end := i + chunkSize
		more := 1
		if end >= len(encoded) {
			end = len(encoded)
			more = 0
		}
		chunk := encoded[i:end]
		if i == 0 {
			fmt.Fprintf(&b, "\x1b_Ga=T,f=100,c=%d,r=%d,C=1,q=2,m=%d;%s\x1b\\", cols, rows, more, chunk)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	return b.String()
}

// EncodeITerm2Image encodes PNG bytes into an iTerm2 OSC 1337 inline image escape sequence.
func EncodeITerm2Image(pngData []byte, cols, rows int) string {
	if len(pngData) == 0 || cols <= 0 || rows <= 0 {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString(pngData)
	return fmt.Sprintf(
		"\x1b]1337;File=inline=1;width=%d;height=%d;preserveAspectRatio=1;size=%d:%s\x07",
		cols, rows, len(pngData), encoded,
	)
}

// RenderHalfBlockThumbnail renders img into ANSI 24-bit half-block ('▀') rows
// fitting within maxCols x maxRows terminal cells while preserving aspect ratio.
func RenderHalfBlockThumbnail(img image.Image, maxCols, maxRows int) []string {
	if img == nil || maxCols <= 0 || maxRows <= 0 {
		return nil
	}
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}

	maxPixW := maxCols
	maxPixH := maxRows * 2
	targetW, targetH := fitDimensions(srcW, srcH, maxPixW, maxPixH)
	if targetW < 1 {
		targetW = 1
	}
	if targetH < 2 {
		targetH = 2
	}
	if targetH%2 != 0 {
		if targetH+1 <= maxPixH {
			targetH++
		} else if targetH > 2 {
			targetH--
		}
	}

	rows := make([]string, 0, targetH/2)
	for py := 0; py < targetH; py += 2 {
		var line strings.Builder
		for px := 0; px < targetW; px++ {
			sx := bounds.Min.X + (px*srcW)/targetW
			syTop := bounds.Min.Y + (py*srcH)/targetH
			syBot := bounds.Min.Y + ((py+1)*srcH)/targetH
			if syBot >= bounds.Max.Y {
				syBot = bounds.Max.Y - 1
			}
			r1, g1, b1 := rgba8(img.At(sx, syTop))
			r2, g2, b2 := rgba8(img.At(sx, syBot))
			fmt.Fprintf(&line, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", r1, g1, b1, r2, g2, b2)
		}
		line.WriteString("\x1b[0m")
		rows = append(rows, line.String())
	}
	return rows
}

func rgba8(c color.Color) (uint8, uint8, uint8) {
	r, g, b, a := c.RGBA()
	if a == 0 {
		// Blend transparent pixels onto dark terminal background (#1E2030).
		return 30, 32, 48
	}
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}

func fitDimensions(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 || maxW <= 0 || maxH <= 0 {
		return 0, 0
	}
	scaleW := float64(maxW) / float64(srcW)
	scaleH := float64(maxH) / float64(srcH)
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	if scale > 1 {
		scale = 1
	}
	w := int(float64(srcW)*scale + 0.5)
	h := int(float64(srcH)*scale + 0.5)
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

func downscaleImage(img image.Image, maxPx int) image.Image {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= maxPx && srcH <= maxPx {
		return img
	}
	dstW, dstH := fitDimensions(srcW, srcH, maxPx, maxPx)
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := b.Min.Y + (y*srcH)/dstH
		for x := 0; x < dstW; x++ {
			sx := b.Min.X + (x*srcW)/dstW
			dst.Set(x, y, img.At(sx, sy))
		}
	}
	return dst
}

// GenerateThumbnailPNG produces a resized PNG thumbnail for an image or PDF file.
// On macOS it uses `qlmanage -t` (great for PDFs, HEIC, SVG, WebP) and `sips` fallback,
// with a pure-Go decoder/resizer fallback for PNG/JPEG/GIF on any platform.
func GenerateThumbnailPNG(srcPath string, maxPx int) ([]byte, int, int, error) {
	if maxPx <= 0 {
		maxPx = 480
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(srcPath)), ".")

	// For PDFs or macOS-native image formats (HEIC, SVG, WebP, TIFF), prefer qlmanage -t then sips.
	if runtime.GOOS == "darwin" {
		if IsPDFExt(ext) || ext == "heic" || ext == "heif" || ext == "svg" || ext == "webp" || ext == "tiff" || ext == "tif" {
			if data, w, h, err := generateViaQLManage(srcPath, maxPx); err == nil {
				return data, w, h, nil
			}
			if data, w, h, err := generateViaSips(srcPath, maxPx); err == nil {
				return data, w, h, nil
			}
		} else {
			// Standard images: try fast pure-Go first, then sips/qlmanage fallback.
			if data, w, h, err := generateViaGoStdlib(srcPath, maxPx); err == nil {
				return data, w, h, nil
			}
			if data, w, h, err := generateViaSips(srcPath, maxPx); err == nil {
				return data, w, h, nil
			}
			if data, w, h, err := generateViaQLManage(srcPath, maxPx); err == nil {
				return data, w, h, nil
			}
		}
		return nil, 0, 0, fmt.Errorf("unable to generate thumbnail for %s", filepath.Base(srcPath))
	}

	return generateViaGoStdlib(srcPath, maxPx)
}

func generateViaGoStdlib(srcPath string, maxPx int) ([]byte, int, int, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = f.Close() }()

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, 0, 0, err
	}
	origB := img.Bounds()
	scaled := downscaleImage(img, maxPx)
	var buf bytes.Buffer
	if err := png.Encode(&buf, scaled); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), origB.Dx(), origB.Dy(), nil
}

func generateViaQLManage(srcPath string, maxPx int) ([]byte, int, int, error) {
	qlPath, err := exec.LookPath("qlmanage")
	if err != nil {
		return nil, 0, 0, err
	}
	tmpDir, err := os.MkdirTemp("", "hummingbird-ql-*")
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, qlPath, "-t", "-s", fmt.Sprintf("%d", maxPx), "-o", tmpDir, srcPath)
	if err := cmd.Run(); err != nil {
		return nil, 0, 0, err
	}

	expected := filepath.Join(tmpDir, filepath.Base(srcPath)+".png")
	data, err := os.ReadFile(expected)
	if err != nil {
		// Fallback: pick first .png produced in tmpDir.
		entries, readErr := os.ReadDir(tmpDir)
		if readErr != nil {
			return nil, 0, 0, err
		}
		for _, e := range entries {
			if strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
				data, err = os.ReadFile(filepath.Join(tmpDir, e.Name()))
				break
			}
		}
		if err != nil {
			return nil, 0, 0, err
		}
	}
	cfg, _, decErr := image.DecodeConfig(bytes.NewReader(data))
	if decErr != nil {
		return data, 0, 0, nil
	}
	return data, cfg.Width, cfg.Height, nil
}

func generateViaSips(srcPath string, maxPx int) ([]byte, int, int, error) {
	sipsPath, err := exec.LookPath("sips")
	if err != nil {
		return nil, 0, 0, err
	}
	tmpDir, err := os.MkdirTemp("", "hummingbird-sips-*")
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	outPath := filepath.Join(tmpDir, "thumb.png")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, sipsPath, "-s", "format", "png", "-Z", fmt.Sprintf("%d", maxPx), srcPath, "--out", outPath)
	if err := cmd.Run(); err != nil {
		return nil, 0, 0, err
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, 0, 0, err
	}
	cfg, _, decErr := image.DecodeConfig(bytes.NewReader(data))
	if decErr != nil {
		return data, 0, 0, nil
	}
	return data, cfg.Width, cfg.Height, nil
}

// RenderThumbnailLines renders PNG bytes into preview pane lines for the given protocol.
func RenderThumbnailLines(pngData []byte, proto TermImageProtocol, cols, rows int) []string {
	if len(pngData) == 0 || cols <= 0 || rows <= 0 || proto == imgProtoNone {
		return nil
	}
	switch proto {
	case imgProtoKitty:
		seq := EncodeKittyGraphics(pngData, cols, rows)
		if seq == "" {
			return nil
		}
		lines := make([]string, rows)
		lines[0] = seq
		return lines

	case imgProtoITerm2:
		seq := EncodeITerm2Image(pngData, cols, rows)
		if seq == "" {
			return nil
		}
		lines := make([]string, rows)
		lines[0] = seq
		return lines

	case imgProtoHalfBlock:
		img, _, err := image.Decode(bytes.NewReader(pngData))
		if err != nil {
			return nil
		}
		return RenderHalfBlockThumbnail(img, cols, rows)
	}
	return nil
}

type thumbCacheEntry struct {
	lines []string
	proto TermImageProtocol
	err   string
}

type previewThumbState struct {
	cache         map[string]thumbCacheEntry
	pendingKey    string
	seq           int
	hadKittyImage bool
	clearKitty    bool
}

type previewThumbLoadedMsg struct {
	seq   int
	key   string
	entry thumbCacheEntry
}

func (m Model) activeImageProtocol() TermImageProtocol {
	if m.imageProtoFn != nil {
		return m.imageProtoFn()
	}
	return DetectImageProtocol()
}

func (m Model) previewThumbBoxSize() (cols, rows int) {
	fw := m.frameWidth()
	contentW := fw
	if m.showSidebar && fw >= 64 {
		contentW = fw - 22 - 2
	}
	if contentW < 68 {
		return 0, 0
	}
	previewW := contentW * 44 / 100
	if contentW >= 96 {
		previewW = contentW * 38 / 100
		if previewW < 26 {
			previewW = 26
		}
	}
	paneH := m.maxEntryLines()
	if paneH > 23 {
		paneH = 23
	}
	if paneH < 8 {
		paneH = 8
	}
	innerW := previewW - 4
	if innerW < 12 {
		innerW = 12
	}
	innerH := paneH - 2
	// Reserve 3 lines for title/kind/spacer + 2 lines for metadata footer.
	thumbRows := innerH - 6
	if thumbRows < 4 {
		thumbRows = 4
	}
	return innerW, thumbRows
}

func thumbCacheKey(entry Entry, proto TermImageProtocol, cols, rows int) string {
	return fmt.Sprintf("%s|%d|%d|%d|%dx%d",
		filepath.Clean(entry.Path),
		entry.Size,
		entry.ModTime.UnixNano(),
		proto,
		cols,
		rows,
	)
}

// maybeLoadPreviewThumb triggers async thumbnail generation for the currently highlighted
// image/PDF entry when the preview pane is visible.
func (m *Model) maybeLoadPreviewThumb() tea.Cmd {
	if !m.previewPane || m.view != viewBrowse || m.agentPane.open || m.dualPane {
		if m.previewThumb.hadKittyImage {
			m.previewThumb.clearKitty = true
			m.previewThumb.hadKittyImage = false
		}
		return nil
	}

	proto := m.activeImageProtocol()
	if proto == imgProtoNone {
		return nil
	}

	entry, ok := m.activePreviewEntry()
	if !ok || !IsThumbnailCandidate(entry) {
		if m.previewThumb.hadKittyImage {
			m.previewThumb.clearKitty = true
			m.previewThumb.hadKittyImage = false
		}
		return nil
	}

	cols, rows := m.previewThumbBoxSize()
	if cols <= 0 || rows <= 0 {
		return nil
	}

	key := thumbCacheKey(entry, proto, cols, rows)
	if m.previewThumb.cache != nil {
		if cached, found := m.previewThumb.cache[key]; found {
			if cached.proto == imgProtoKitty && len(cached.lines) > 0 {
				m.previewThumb.hadKittyImage = true
				m.previewThumb.clearKitty = false
			}
			return nil
		}
	}
	if m.previewThumb.pendingKey == key {
		return nil
	}

	m.previewThumb.seq++
	seq := m.previewThumb.seq
	m.previewThumb.pendingKey = key

	genFn := m.generateThumbFn
	if genFn == nil {
		genFn = GenerateThumbnailPNG
	}
	srcPath := entry.Path
	maxPx := cols * 16
	if maxPx < 320 {
		maxPx = 320
	}
	if maxPx > 640 {
		maxPx = 640
	}

	return func() tea.Msg {
		pngData, _, _, err := genFn(srcPath, maxPx)
		if err != nil {
			return previewThumbLoadedMsg{
				seq: seq,
				key: key,
				entry: thumbCacheEntry{
					proto: proto,
					err:   err.Error(),
				},
			}
		}
		lines := RenderThumbnailLines(pngData, proto, cols, rows)
		return previewThumbLoadedMsg{
			seq: seq,
			key: key,
			entry: thumbCacheEntry{
				lines: lines,
				proto: proto,
			},
		}
	}
}

func (m Model) handlePreviewThumbLoaded(msg previewThumbLoadedMsg) (tea.Model, tea.Cmd) {
	if m.previewThumb.cache == nil {
		m.previewThumb.cache = make(map[string]thumbCacheEntry)
	}
	if len(m.previewThumb.cache) >= 64 {
		m.previewThumb.cache = make(map[string]thumbCacheEntry)
	}
	m.previewThumb.cache[msg.key] = msg.entry
	if m.previewThumb.pendingKey == msg.key {
		m.previewThumb.pendingKey = ""
	}
	if msg.entry.proto == imgProtoKitty && len(msg.entry.lines) > 0 {
		m.previewThumb.hadKittyImage = true
		m.previewThumb.clearKitty = false
	}
	return m, nil
}
