package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type dragOutDoneMsg struct {
	count     int
	firstName string
	err       error
}

var dragHelperBuildMu sync.Mutex

// dragHelperSwiftSource is a self-contained macOS AppKit floating shelf
// (dragon-style) that lets users drag local files directly out of the terminal
// into GUI apps like Slack, Mail, Chrome, Figma, or Finder.
const dragHelperSwiftSource = `
import AppKit
import Foundation

final class DragPanel: NSPanel {
    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { false }

    override func cancelOperation(_ sender: Any?) {
        NSApp.terminate(nil)
    }

    override func keyDown(with event: NSEvent) {
        if event.keyCode == 53 { // Escape
            NSApp.terminate(nil)
            return
        }
        if let chars = event.charactersIgnoringModifiers?.lowercased() {
            if chars == "q" || (chars == "w" && event.modifierFlags.contains(.command)) {
                NSApp.terminate(nil)
                return
            }
        }
        super.keyDown(with: event)
    }
}

final class DragSourceView: NSView, NSDraggingSource {
    let urls: [URL]
    let closeOnDrop: Bool
    var onDropSuccess: (() -> Void)?

    private var mouseDownEvent: NSEvent?
    private var dragStarted = false
    private var isHovered = false
    private var trackingAreaRef: NSTrackingArea?
    private let bgLayerColor: NSColor
    private let hoverLayerColor: NSColor

    init(frame: NSRect, urls: [URL], closeOnDrop: Bool, bgColor: NSColor, hoverColor: NSColor) {
        self.urls = urls
        self.closeOnDrop = closeOnDrop
        self.bgLayerColor = bgColor
        self.hoverLayerColor = hoverColor
        super.init(frame: frame)
        wantsLayer = true
        layer?.cornerRadius = 8
        layer?.backgroundColor = bgColor.cgColor
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool {
        return true
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let area = trackingAreaRef {
            removeTrackingArea(area)
        }
        let area = NSTrackingArea(
            rect: bounds,
            options: [.mouseEnteredAndExited, .activeAlways, .inVisibleRect],
            owner: self,
            userInfo: nil
        )
        addTrackingArea(area)
        trackingAreaRef = area
    }

    override func mouseEntered(with event: NSEvent) {
        isHovered = true
        layer?.backgroundColor = hoverLayerColor.cgColor
        NSCursor.openHand.set()
    }

    override func mouseExited(with event: NSEvent) {
        isHovered = false
        layer?.backgroundColor = bgLayerColor.cgColor
        NSCursor.arrow.set()
    }

    override func mouseDown(with event: NSEvent) {
        mouseDownEvent = event
        dragStarted = false
        NSCursor.closedHand.set()
    }

    override func mouseUp(with event: NSEvent) {
        mouseDownEvent = nil
        dragStarted = false
        if isHovered {
            NSCursor.openHand.set()
        } else {
            NSCursor.arrow.set()
        }
    }

    override func mouseDragged(with event: NSEvent) {
        guard !dragStarted, let downEvent = mouseDownEvent, !urls.isEmpty else { return }
        let dx = event.locationInWindow.x - downEvent.locationInWindow.x
        let dy = event.locationInWindow.y - downEvent.locationInWindow.y
        if hypot(dx, dy) < 3.0 {
            return
        }
        dragStarted = true

        let localPt = convert(downEvent.locationInWindow, from: nil)
        var items: [NSDraggingItem] = []
        let iconSize: CGFloat = 44
        for (idx, url) in urls.enumerated() {
            let item = NSDraggingItem(pasteboardWriter: url as NSURL)
            let icon = NSWorkspace.shared.icon(forFile: url.path)
            icon.size = NSSize(width: iconSize, height: iconSize)
            let offset = CGFloat(min(idx, 5)) * 4.0
            let dragFrame = NSRect(
                x: localPt.x - iconSize / 2.0 + offset,
                y: localPt.y - iconSize / 2.0 - offset,
                width: iconSize,
                height: iconSize
            )
            item.setDraggingFrame(dragFrame, contents: icon)
            items.append(item)
        }

        let session = beginDraggingSession(with: items, event: downEvent, source: self)
        session.draggingFormation = urls.count > 1 ? .pile : .none
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        return [.copy, .link, .generic]
    }

    func draggingSession(_ session: NSDraggingSession, endedAt screenPoint: NSPoint, operation: NSDragOperation) {
        dragStarted = false
        mouseDownEvent = nil
        NSCursor.arrow.set()
        if operation != [] {
            onDropSuccess?()
            if closeOnDrop {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) {
                    NSApp.terminate(nil)
                }
            }
        }
    }
}

final class FlippedView: NSView {
    override var isFlipped: Bool { true }
}

final class DragAppDelegate: NSObject, NSApplicationDelegate {
    let urls: [URL]
    var panel: DragPanel?

    init(urls: [URL]) {
        self.urls = urls
        super.init()
    }

    @objc func closeClicked() {
        NSApp.terminate(nil)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let teal = NSColor(calibratedRed: 0.306, green: 0.788, blue: 0.690, alpha: 1.0) // #4EC9B0
        let panelWidth: CGFloat = 320
        let headerHeight: CGFloat = 38
        let allBarHeight: CGFloat = urls.count > 1 ? 42 : 0
        let rowHeight: CGFloat = 46
        let rowSpacing: CGFloat = 6
        let visibleRows = min(urls.count, 6)
        let listHeight = CGFloat(visibleRows) * rowHeight + CGFloat(max(0, visibleRows - 1)) * rowSpacing
        let footerHeight: CGFloat = 24
        let pad: CGFloat = 12
        let panelHeight = pad + headerHeight + (allBarHeight > 0 ? allBarHeight + 8 : 0) + listHeight + 8 + footerHeight + pad

        // Position near mouse cursor, clamped to visible screen bounds.
        let mouse = NSEvent.mouseLocation
        let screen = NSScreen.screens.first(where: { NSMouseInRect(mouse, $0.frame, false) }) ?? NSScreen.main
        let visible = screen?.visibleFrame ?? NSRect(x: 100, y: 100, width: 1200, height: 800)
        var originX = mouse.x - panelWidth / 2.0
        var originY = mouse.y - panelHeight + 36.0
        originX = max(visible.minX + 12, min(originX, visible.maxX - panelWidth - 12))
        originY = max(visible.minY + 12, min(originY, visible.maxY - panelHeight - 12))

        let rect = NSRect(x: originX, y: originY, width: panelWidth, height: panelHeight)
        let panel = DragPanel(
            contentRect: rect,
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        panel.level = .floating
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.hidesOnDeactivate = false
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        panel.isMovableByWindowBackground = true

        let effect = NSVisualEffectView(frame: NSRect(origin: .zero, size: rect.size))
        effect.material = .hudWindow
        effect.blendingMode = .behindWindow
        effect.state = .active
        effect.appearance = NSAppearance(named: .darkAqua)
        effect.wantsLayer = true
        effect.layer?.cornerRadius = 14
        effect.layer?.masksToBounds = true
        effect.layer?.borderWidth = 1.0
        effect.layer?.borderColor = NSColor(white: 1.0, alpha: 0.14).cgColor

        let root = FlippedView(frame: effect.bounds)
        effect.addSubview(root)

        var y: CGFloat = pad

        // Header
        let titleLabel = NSTextField(labelWithString: "HUMMINGBIRD")
        titleLabel.font = NSFont.systemFont(ofSize: 11, weight: .bold)
        titleLabel.textColor = teal
        titleLabel.frame = NSRect(x: pad, y: y + 2, width: 150, height: 16)
        root.addSubview(titleLabel)

        let subtitleText = urls.count == 1 ? "Drag item into any app" : "\(urls.count) items ready to drag"
        let subLabel = NSTextField(labelWithString: subtitleText)
        subLabel.font = NSFont.systemFont(ofSize: 11, weight: .regular)
        subLabel.textColor = NSColor(white: 0.78, alpha: 1.0)
        subLabel.frame = NSRect(x: pad, y: y + 17, width: panelWidth - pad * 2 - 28, height: 15)
        root.addSubview(subLabel)

        let closeBtn = NSButton(frame: NSRect(x: panelWidth - pad - 22, y: y + 4, width: 22, height: 22))
        closeBtn.title = "×"
        closeBtn.bezelStyle = .inline
        closeBtn.isBordered = false
        closeBtn.font = NSFont.systemFont(ofSize: 16, weight: .medium)
        closeBtn.contentTintColor = NSColor(white: 0.72, alpha: 1.0)
        closeBtn.target = self
        closeBtn.action = #selector(closeClicked)
        root.addSubview(closeBtn)

        y += headerHeight

        // Multi-file "Drag All" handle
        if urls.count > 1 {
            let allBar = DragSourceView(
                frame: NSRect(x: pad, y: y, width: panelWidth - pad * 2, height: allBarHeight),
                urls: urls,
                closeOnDrop: true,
                bgColor: teal.withAlphaComponent(0.18),
                hoverColor: teal.withAlphaComponent(0.30)
            )
            allBar.layer?.borderWidth = 1.0
            allBar.layer?.borderColor = teal.withAlphaComponent(0.45).cgColor

            let grip = NSTextField(labelWithString: "⠿  Drag all \(urls.count) items together")
            grip.font = NSFont.systemFont(ofSize: 12.5, weight: .semibold)
            grip.textColor = NSColor(white: 0.96, alpha: 1.0)
            grip.alignment = .center
            grip.frame = NSRect(x: 8, y: 12, width: allBar.bounds.width - 16, height: 18)
            allBar.addSubview(grip)

            root.addSubview(allBar)
            y += allBarHeight + 8
        }

        // Scrollable file list
        let scroll = NSScrollView(frame: NSRect(x: pad, y: y, width: panelWidth - pad * 2, height: listHeight))
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = urls.count > visibleRows
        scroll.autohidesScrollers = true
        scroll.borderType = .noBorder

        let totalContentHeight = CGFloat(urls.count) * rowHeight + CGFloat(max(0, urls.count - 1)) * rowSpacing
        let docView = FlippedView(frame: NSRect(x: 0, y: 0, width: scroll.bounds.width, height: totalContentHeight))

        for (i, url) in urls.enumerated() {
            let rowY = CGFloat(i) * (rowHeight + rowSpacing)
            let row = DragSourceView(
                frame: NSRect(x: 0, y: rowY, width: docView.bounds.width, height: rowHeight),
                urls: [url],
                closeOnDrop: urls.count == 1,
                bgColor: NSColor(white: 1.0, alpha: 0.07),
                hoverColor: NSColor(white: 1.0, alpha: 0.15)
            )

            let iconView = NSImageView(frame: NSRect(x: 8, y: 7, width: 32, height: 32))
            iconView.image = NSWorkspace.shared.icon(forFile: url.path)
            iconView.imageScaling = .scaleProportionallyUpOrDown
            row.addSubview(iconView)

            let nameLabel = NSTextField(labelWithString: url.lastPathComponent)
            nameLabel.font = NSFont.systemFont(ofSize: 12.5, weight: .medium)
            nameLabel.textColor = NSColor(white: 0.95, alpha: 1.0)
            nameLabel.lineBreakMode = .byTruncatingMiddle
            nameLabel.frame = NSRect(x: 48, y: 7, width: row.bounds.width - 68, height: 17)
            row.addSubview(nameLabel)

            let parentDir = url.deletingLastPathComponent().lastPathComponent
            let metaLabel = NSTextField(labelWithString: parentDir.isEmpty ? url.path : parentDir)
            metaLabel.font = NSFont.systemFont(ofSize: 10.5, weight: .regular)
            metaLabel.textColor = NSColor(white: 0.62, alpha: 1.0)
            metaLabel.lineBreakMode = .byTruncatingMiddle
            metaLabel.frame = NSRect(x: 48, y: 24, width: row.bounds.width - 68, height: 14)
            row.addSubview(metaLabel)

            let statusBadge = NSTextField(labelWithString: "⠿")
            statusBadge.font = NSFont.systemFont(ofSize: 13, weight: .regular)
            statusBadge.textColor = NSColor(white: 0.55, alpha: 1.0)
            statusBadge.alignment = .right
            statusBadge.frame = NSRect(x: row.bounds.width - 24, y: 14, width: 16, height: 18)
            row.addSubview(statusBadge)

            row.onDropSuccess = {
                statusBadge.stringValue = "✓"
                statusBadge.textColor = teal
            }

            docView.addSubview(row)
        }

        scroll.documentView = docView
        root.addSubview(scroll)
        y += listHeight + 8

        // Footer hint
        let hint = NSTextField(labelWithString: "Drag to Slack, Mail, Chrome, Figma · Esc to close")
        hint.font = NSFont.systemFont(ofSize: 10, weight: .regular)
        hint.textColor = NSColor(white: 0.56, alpha: 1.0)
        hint.alignment = .center
        hint.frame = NSRect(x: pad, y: y + 2, width: panelWidth - pad * 2, height: 16)
        root.addSubview(hint)

        panel.contentView = effect
        panel.orderFrontRegardless()
        self.panel = panel
    }
}

let rawArgs = Array(CommandLine.arguments.dropFirst())
let fm = FileManager.default
var fileURLs: [URL] = []
var seen = Set<String>()
for arg in rawArgs {
    let url = URL(fileURLWithPath: arg).standardizedFileURL
    if !seen.contains(url.path) && fm.fileExists(atPath: url.path) {
        seen.insert(url.path)
        fileURLs.append(url)
    }
}

if fileURLs.isEmpty {
    fputs("hummingbird-drag: no existing local files provided\n", stderr)
    exit(1)
}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let delegate = DragAppDelegate(urls: fileURLs)
app.delegate = delegate
app.run()
`

// PrepareDragPaths validates, normalizes, and deduplicates candidate paths for
// drag-and-drop export. Remote paths are rejected because OS drag sessions
// require local filesystem URLs.
func PrepareDragPaths(rawPaths []string) ([]string, error) {
	if len(rawPaths) == 0 {
		return nil, fmt.Errorf("no files selected to drag")
	}

	out := make([]string, 0, len(rawPaths))
	seen := make(map[string]bool, len(rawPaths))
	remoteSkipped := 0

	for _, raw := range rawPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if IsRemotePath(p) {
			remoteSkipped++
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = filepath.Clean(p)
		}
		if seen[abs] {
			continue
		}
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		seen[abs] = true
		out = append(out, abs)
	}

	if len(out) == 0 {
		if remoteSkipped > 0 {
			return nil, fmt.Errorf("drag-and-drop requires local files (remote paths are not supported)")
		}
		return nil, fmt.Errorf("no existing local files selected to drag")
	}
	return out, nil
}

// dragHelperCachePath returns the content-addressed path for the compiled macOS drag helper.
func dragHelperCachePath() string {
	sum := sha256.Sum256([]byte(dragHelperSwiftSource))
	hash := hex.EncodeToString(sum[:8])
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "hummingbird", "hummingbird-drag-"+hash)
}

// ensureMacOSDragHelper compiles and caches the native AppKit drag helper binary.
func ensureMacOSDragHelper() (string, error) {
	dragHelperBuildMu.Lock()
	defer dragHelperBuildMu.Unlock()

	binPath := dragHelperCachePath()
	if info, err := os.Stat(binPath); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return binPath, nil
	}

	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		return "", fmt.Errorf("swiftc not found (install Xcode Command Line Tools: xcode-select --install)")
	}

	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		return "", err
	}

	tmpDir, err := os.MkdirTemp("", "hummingbird-drag-build-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	srcPath := filepath.Join(tmpDir, "main.swift")
	if err := os.WriteFile(srcPath, []byte(dragHelperSwiftSource), 0o600); err != nil {
		return "", err
	}

	tmpBin := binPath + ".tmp"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, swiftc, "-O", "-framework", "AppKit", srcPath, "-o", tmpBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpBin)
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return "", fmt.Errorf("failed to build macOS drag helper: %v: %s", err, msg)
		}
		return "", fmt.Errorf("failed to build macOS drag helper: %v", err)
	}

	if err := os.Chmod(tmpBin, 0o755); err != nil {
		_ = os.Remove(tmpBin)
		return "", err
	}
	if err := os.Rename(tmpBin, binPath); err != nil {
		_ = os.Remove(tmpBin)
		return "", err
	}
	return binPath, nil
}

// LaunchDragOutWindow opens a native floating drag-and-drop shelf for the given local paths.
// On macOS it launches Hummingbird's built-in AppKit helper; on Linux it falls back to dragon-drop/dragon.
func LaunchDragOutWindow(paths []string) error {
	cleanPaths, err := PrepareDragPaths(paths)
	if err != nil {
		return err
	}

	switch runtime.GOOS {
	case "darwin":
		helperBin, err := ensureMacOSDragHelper()
		if err != nil {
			return err
		}
		cmd := exec.Command(helperBin, cleanPaths...)
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
		return nil

	default:
		for _, bin := range []string{"dragon-drop", "dragon"} {
			if p, err := exec.LookPath(bin); err == nil {
				args := append([]string{"--and-exit"}, cleanPaths...)
				cmd := exec.Command(p, args...)
				if err := cmd.Start(); err != nil {
					return err
				}
				go func() { _ = cmd.Wait() }()
				return nil
			}
		}
		return fmt.Errorf("drag-and-drop is natively supported on macOS (or install dragon-drop on Linux)")
	}
}

func (m Model) dragTargetEntries() []Entry {
	targets := m.targetEntries()
	if len(targets) > 0 {
		return targets
	}
	if entry, ok := m.activePreviewEntry(); ok {
		return []Entry{entry}
	}
	return nil
}

func (m Model) startDragOut() (tea.Model, tea.Cmd) {
	targets := m.dragTargetEntries()
	if len(targets) == 0 {
		m.statusMsg = "No file selected to drag"
		return m, nil
	}

	paths := make([]string, 0, len(targets))
	for _, t := range targets {
		paths = append(paths, t.Path)
	}
	cleanPaths, err := PrepareDragPaths(paths)
	if err != nil {
		m.errMsg = fmt.Sprintf("Drag failed: %v", err)
		return m, nil
	}

	dragFn := m.dragOutFn
	if dragFn == nil {
		dragFn = LaunchDragOutWindow
	}

	firstName := filepath.Base(cleanPaths[0])
	count := len(cleanPaths)
	m.errMsg = ""
	if count == 1 {
		m.statusMsg = fmt.Sprintf("Opening drag window for %q…", firstName)
	} else {
		m.statusMsg = fmt.Sprintf("Opening drag window for %d items…", count)
	}

	return m, func() tea.Msg {
		err := dragFn(cleanPaths)
		return dragOutDoneMsg{
			count:     count,
			firstName: firstName,
			err:       err,
		}
	}
}

func (m Model) handleDragOutDone(msg dragOutDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.errMsg = fmt.Sprintf("Drag failed: %v", msg.err)
		m.statusMsg = ""
		return m, nil
	}
	m.errMsg = ""
	if msg.count == 1 {
		m.statusMsg = fmt.Sprintf("Drag window ready for %q", msg.firstName)
	} else {
		m.statusMsg = fmt.Sprintf("Drag window ready for %d items", msg.count)
	}
	return m, nil
}
