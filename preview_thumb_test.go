package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x * 255) / max(w, 1)),
				G: uint8((y * 255) / max(h, 1)),
				B: 180,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func TestDetectImageProtocolFromEnv(t *testing.T) {
	envMap := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	cases := []struct {
		name string
		env  map[string]string
		want TermImageProtocol
	}{
		{"kitty window", map[string]string{"KITTY_WINDOW_ID": "1"}, imgProtoKitty},
		{"ghostty", map[string]string{"TERM_PROGRAM": "ghostty"}, imgProtoKitty},
		{"iterm2", map[string]string{"TERM_PROGRAM": "iTerm.app"}, imgProtoITerm2},
		{"wezterm", map[string]string{"TERM_PROGRAM": "WezTerm"}, imgProtoITerm2},
		{"warp", map[string]string{"TERM_PROGRAM": "WarpTerminal"}, imgProtoITerm2},
		{"apple terminal fallback", map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, imgProtoHalfBlock},
		{"override kitty", map[string]string{"TERM_PROGRAM": "Apple_Terminal", "HUMMINGBIRD_IMAGE_PROTOCOL": "kitty"}, imgProtoKitty},
		{"override iterm2", map[string]string{"HUMMINGBIRD_IMAGE_PROTOCOL": "iterm2"}, imgProtoITerm2},
		{"override blocks", map[string]string{"KITTY_WINDOW_ID": "1", "HUMMINGBIRD_IMAGE_PROTOCOL": "blocks"}, imgProtoHalfBlock},
		{"override none", map[string]string{"KITTY_WINDOW_ID": "1", "HUMMINGBIRD_IMAGE_PROTOCOL": "none"}, imgProtoNone},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectImageProtocolFromEnv(envMap(tc.env)); got != tc.want {
				t.Fatalf("DetectImageProtocolFromEnv(%v) = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

func TestEncodeKittyGraphicsSingleAndMultiChunk(t *testing.T) {
	small := []byte("small-png-bytes")
	seq := EncodeKittyGraphics(small, 30, 12)
	if !strings.HasPrefix(seq, KittyClearSequence()) {
		t.Fatalf("expected KittyClearSequence prefix")
	}
	if !strings.Contains(seq, "\x1b_Ga=T,f=100,c=30,r=12,C=1,q=2,m=0;") {
		t.Fatalf("expected single-chunk Kitty APC header, got %q", seq)
	}

	// Large payload (> 4096 base64 chars) must be chunked with m=1 then m=0
	large := bytes.Repeat([]byte("A"), 5000)
	multi := EncodeKittyGraphics(large, 40, 15)
	if !strings.Contains(multi, "a=T,f=100,c=40,r=15,C=1,q=2,m=1;") {
		t.Fatalf("expected m=1 on first chunk")
	}
	if !strings.Contains(multi, "\x1b_Gm=0;") {
		t.Fatalf("expected m=0 on final chunk")
	}
}

func TestEncodeITerm2Image(t *testing.T) {
	data := []byte("fake-png")
	seq := EncodeITerm2Image(data, 32, 10)
	if !strings.HasPrefix(seq, "\x1b]1337;File=inline=1;width=32;height=10;preserveAspectRatio=1;size=8:") {
		t.Fatalf("unexpected iTerm2 OSC 1337 header: %q", seq)
	}
	if !strings.HasSuffix(seq, "\x07") {
		t.Fatalf("expected BEL terminator on OSC 1337")
	}
}

func TestRenderHalfBlockThumbnailAndDownscale(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	if err := os.WriteFile(imgPath, makeTestPNG(t, 120, 80), 0o644); err != nil {
		t.Fatal(err)
	}

	pngData, origW, origH, err := GenerateThumbnailPNG(imgPath, 40)
	if err != nil {
		t.Fatalf("GenerateThumbnailPNG failed: %v", err)
	}
	if origW != 120 || origH != 80 {
		t.Fatalf("expected original dims 120x80, got %dx%d", origW, origH)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("DecodeConfig on resized thumbnail failed: %v", err)
	}
	if cfg.Width > 40 || cfg.Height > 40 {
		t.Fatalf("expected thumbnail bounded by 40px, got %dx%d", cfg.Width, cfg.Height)
	}

	lines := RenderThumbnailLines(pngData, imgProtoHalfBlock, 20, 8)
	if len(lines) == 0 || len(lines) > 8 {
		t.Fatalf("expected 1..8 half-block rows, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "▀") || !strings.Contains(lines[0], "\x1b[38;2;") {
		t.Fatalf("expected ANSI 24-bit half-block characters in row 0, got %q", lines[0])
	}
}

func TestPreviewPaneInlineThumbnailsAndKittyClear(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "a_photo.png")
	pdfPath := filepath.Join(dir, "b_doc.pdf")
	txtPath := filepath.Join(dir, "c_notes.txt")

	samplePNG := makeTestPNG(t, 40, 30)
	if err := os.WriteFile(imgPath, samplePNG, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n%fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txtPath, []byte("plain text file"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel(dir, NewStyles(nil))
	m.width = 120
	m.height = 30
	m.mode = modeCursor
	m.cursor = 0
	m.imageProtoFn = func() TermImageProtocol { return imgProtoKitty }
	m.generateThumbFn = func(srcPath string, maxPx int) ([]byte, int, int, error) {
		return samplePNG, 40, 30, nil
	}

	// Press 'P' to enable preview pane -> should queue thumbnail cmd for a_photo.png
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'P'}})
	m = updated.(Model)
	if !m.previewPane {
		t.Fatalf("expected previewPane enabled")
	}
	if cmd == nil {
		t.Fatalf("expected async thumbnail tea.Cmd when previewing PNG")
	}

	// Execute thumbnail load
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	view := m.View()
	if !strings.Contains(view, "\x1b_Ga=T,f=100,") {
		t.Fatalf("expected Kitty Graphics sequence in preview pane View")
	}
	if !strings.Contains(view, "Image · Kitty") {
		t.Fatalf("expected 'Image · Kitty' header in preview pane")
	}

	// Move down to b_doc.pdf -> should queue PDF thumbnail
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m = updated.(Model)
	if cmd == nil {
		t.Fatalf("expected async thumbnail tea.Cmd when previewing PDF")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	pdfView := m.View()
	if !strings.Contains(pdfView, "PDF Document · Kitty") {
		t.Fatalf("expected 'PDF Document · Kitty' header in preview pane")
	}

	// Move down to c_notes.txt (non-image) -> should trigger Kitty clear sequence
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m = updated.(Model)
	if !m.previewThumb.clearKitty {
		t.Fatalf("expected clearKitty=true when leaving image/PDF preview")
	}
	txtView := m.View()
	if !strings.HasPrefix(txtView, KittyClearSequence()) {
		t.Fatalf("expected KittyClearSequence prefix when clearing previous Kitty image")
	}
}
