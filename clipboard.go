package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// SystemClipboardKind classifies the payload discovered on the OS clipboard.
type SystemClipboardKind int

const (
	sysClipEmpty SystemClipboardKind = iota
	sysClipFiles
	sysClipImage
)

// SystemClipboardContent holds files or an exported image read from the system pasteboard.
type SystemClipboardContent struct {
	Kind      SystemClipboardKind
	Files     []string // Local POSIX file paths from public.file-url items
	ImagePath string   // Temporary file path containing extracted image bytes
	ImageExt  string   // File extension including dot (e.g. ".png", ".jpg")
}

type systemClipboardLoadedMsg struct {
	content      SystemClipboardContent
	err          error
	fromFallback bool
}

const jxaReadPasteboardScript = `
ObjC.import("AppKit");
function run(argv) {
	var tmpPath = argv.length > 0 ? argv[0] : "";
	var pb = $.NSPasteboard.generalPasteboard;
	var items = pb.pasteboardItems;
	var out = [];

	// 1. Prefer file URLs (Finder copies both file URLs and preview icons).
	if (items) {
		for (var i = 0; i < items.count; i++) {
			var item = items.objectAtIndex(i);
			var urlStr = item.stringForType($.NSPasteboardTypeFileURL);
			if (urlStr && !urlStr.isNil()) {
				var url = $.NSURL.URLWithString(urlStr);
				if (url && !url.isNil()) {
					var fileURL = url.filePathURL;
					if (fileURL && !fileURL.isNil()) {
						var p = ObjC.unwrap(fileURL.path);
						if (p) out.push("FILE\t" + p);
					}
				}
			}
		}
	}
	if (out.length > 0) {
		return out.join("\n");
	}

	// 2. Otherwise inspect image payloads (PNG, JPEG, or TIFF converted to PNG).
	if (tmpPath) {
		var pngData = pb.dataForType($.NSPasteboardTypePNG);
		if (pngData && !pngData.isNil() && pngData.length > 0) {
			if (pngData.writeToFileAtomically(tmpPath, true)) {
				return "IMAGE\t.png\t" + tmpPath;
			}
		}
		var jpgData = pb.dataForType("public.jpeg");
		if (jpgData && !jpgData.isNil() && jpgData.length > 0) {
			if (jpgData.writeToFileAtomically(tmpPath, true)) {
				return "IMAGE\t.jpg\t" + tmpPath;
			}
		}
		var tiffData = pb.dataForType($.NSPasteboardTypeTIFF);
		if (tiffData && !tiffData.isNil() && tiffData.length > 0) {
			var rep = $.NSBitmapImageRep.imageRepWithData(tiffData);
			if (rep && !rep.isNil()) {
				var pngType = ($.NSBitmapImageFileTypePNG !== undefined) ? $.NSBitmapImageFileTypePNG : 4;
				var converted = rep.representationUsingTypeProperties(pngType, $({}));
				if (converted && !converted.isNil() && converted.length > 0) {
					if (converted.writeToFileAtomically(tmpPath, true)) {
						return "IMAGE\t.png\t" + tmpPath;
					}
				}
			}
			if (tiffData.writeToFileAtomically(tmpPath, true)) {
				return "IMAGE\t.tiff\t" + tmpPath;
			}
		}
	}

	return "";
}
`

// ParseSystemClipboardOutput parses the tab-delimited output of jxaReadPasteboardScript.
func ParseSystemClipboardOutput(output string) SystemClipboardContent {
	var files []string
	seen := make(map[string]bool)

	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		switch parts[0] {
		case "FILE":
			if len(parts) < 2 {
				continue
			}
			p := strings.TrimSpace(parts[1])
			if p == "" {
				continue
			}
			clean := filepath.Clean(p)
			if !seen[clean] {
				seen[clean] = true
				files = append(files, clean)
			}
		case "IMAGE":
			if len(parts) < 3 {
				continue
			}
			ext := strings.TrimSpace(parts[1])
			imgPath := strings.TrimSpace(parts[2])
			if imgPath != "" && len(files) == 0 {
				return SystemClipboardContent{
					Kind:      sysClipImage,
					ImageExt:  normalizeImageExt(ext),
					ImagePath: imgPath,
				}
			}
		}
	}

	if len(files) > 0 {
		return SystemClipboardContent{
			Kind:  sysClipFiles,
			Files: files,
		}
	}
	return SystemClipboardContent{Kind: sysClipEmpty}
}

func normalizeImageExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ".png"
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

// FormatClipboardImageName builds a clean timestamped filename for pasted clipboard images.
func FormatClipboardImageName(now time.Time, ext string) string {
	return fmt.Sprintf("clipboard-%s%s", now.Format("2006-01-02-150405"), normalizeImageExt(ext))
}

// ReadMacOSClipboard inspects NSPasteboard.generalPasteboard for file URLs or image data.
func ReadMacOSClipboard() (SystemClipboardContent, error) {
	if runtime.GOOS != "darwin" {
		return SystemClipboardContent{}, fmt.Errorf("system clipboard paste is only supported on macOS")
	}

	tmp, err := os.CreateTemp("", "hummingbird-clip-*")
	if err != nil {
		return SystemClipboardContent{}, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", jxaReadPasteboardScript, tmpPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmpPath)
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return SystemClipboardContent{}, fmt.Errorf("%v: %s", err, msg)
		}
		return SystemClipboardContent{}, err
	}

	content := ParseSystemClipboardOutput(string(out))
	if content.Kind != sysClipImage || content.ImagePath != tmpPath {
		_ = os.Remove(tmpPath)
	}
	return content, nil
}

// PasteClipboardImage saves a temporary clipboard image file into destDir with a
// collision-safe timestamped name and removes the temporary file.
func PasteClipboardImage(srcTempPath, destDir, ext string, now time.Time, rfs *RouterFS) (string, error) {
	defer func() {
		if srcTempPath != "" {
			_ = os.Remove(srcTempPath)
		}
	}()

	if srcTempPath == "" {
		return "", fmt.Errorf("missing clipboard image data")
	}
	if _, err := os.Stat(srcTempPath); err != nil {
		return "", err
	}

	name := FormatClipboardImageName(now, ext)
	if IsRemotePath(destDir) {
		if rfs == nil {
			rfs = NewRouterFS(nil)
		}
		dst := JoinRemotePath(destDir, name)
		if err := rfs.Copy(srcTempPath, dst); err != nil {
			return "", err
		}
		return dst, nil
	}

	dst := UniqueDestPath(destDir, name)
	if err := MovePath(srcTempPath, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func (m Model) startSystemClipboardPaste(fromFallback bool) (tea.Model, tea.Cmd) {
	readFn := m.readSystemClipboardFn
	if readFn == nil {
		if runtime.GOOS != "darwin" {
			if fromFallback {
				m.statusMsg = "Clipboard is empty"
			} else {
				m.errMsg = "System clipboard paste is only supported on macOS"
			}
			return m, nil
		}
		readFn = ReadMacOSClipboard
	}

	m.errMsg = ""
	m.statusMsg = "Reading system clipboard…"
	return m, func() tea.Msg {
		content, err := readFn()
		return systemClipboardLoadedMsg{
			content:      content,
			err:          err,
			fromFallback: fromFallback,
		}
	}
}

func (m Model) handleSystemClipboardLoaded(msg systemClipboardLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if msg.content.ImagePath != "" {
			_ = os.Remove(msg.content.ImagePath)
		}
		m.errMsg = fmt.Sprintf("System clipboard failed: %v", msg.err)
		return m, nil
	}

	switch msg.content.Kind {
	case sysClipFiles:
		var valid []string
		for _, p := range msg.content.Files {
			if _, err := os.Lstat(p); err == nil {
				valid = append(valid, p)
			}
		}
		if len(valid) == 0 {
			m.statusMsg = "Clipboard files no longer exist on disk"
			return m, nil
		}
		m.paste = pasteState{
			queue: valid,
			mode:  clipCopy,
		}
		m.continuePaste()
		return m, nil

	case sysClipImage:
		dst, err := PasteClipboardImage(msg.content.ImagePath, m.currentDir, msg.content.ImageExt, time.Now(), m.activeFS())
		if err != nil {
			m.errMsg = fmt.Sprintf("Paste image failed: %v", err)
			return m, nil
		}
		m.reloadDir()
		if !IsRemotePath(dst) {
			m.selectEntryByPath(dst)
		}
		m.errMsg = ""
		m.statusMsg = fmt.Sprintf("Pasted image %q", filepath.Base(dst))
		return m, nil

	default:
		if msg.fromFallback {
			m.statusMsg = "Clipboard is empty"
		} else {
			m.statusMsg = "System clipboard has no files or images"
		}
		return m, nil
	}
}
