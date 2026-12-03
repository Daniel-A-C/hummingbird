package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// MoveToTrash safely moves path to the macOS Trash via Finder AppleScript
// (preserving Finder "Put Back" metadata), falling back to ~/.Trash with
// collision-safe renaming if Finder/osascript is unavailable.
func MoveToTrash(path string) error {
	_, err := MoveToTrashWithRecord(path)
	return err
}

// MoveToTrashWithRecord moves path to Trash and returns the resulting path in Trash
// so session undo can restore it cleanly.
func MoveToTrashWithRecord(path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(absPath); err != nil {
		return "", err
	}

	if runtime.GOOS == "darwin" {
		script := `on run argv
	set targetPath to POSIX file (item 1 of argv)
	tell application "Finder"
		set trashedItem to delete targetPath
		return POSIX path of (trashedItem as alias)
	end tell
end run`
		cmd := exec.Command("osascript", "-e", script, absPath)
		if out, err := cmd.Output(); err == nil {
			return strings.TrimSpace(string(out)), nil
		}
	}

	return moveToTrashFallback(absPath)
}

func moveToTrashFallback(absPath string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("cannot locate home directory for Trash")
	}
	trashDir := filepath.Join(home, ".Trash")
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return "", err
	}

	base := filepath.Base(absPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	dest := filepath.Join(trashDir, base)
	for i := 1; ; i++ {
		if _, err := os.Lstat(dest); os.IsNotExist(err) {
			break
		}
		dest = filepath.Join(trashDir, fmt.Sprintf("%s %d%s", stem, i, ext))
	}
	if err := os.Rename(absPath, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// CreatePath creates a new file or directory under baseDir, automatically creating
// any missing parent directories for nested paths (e.g. "src/ui/button.go").
// A trailing "/" or forceDir=true creates a directory.
func CreatePath(baseDir, input string, forceDir bool) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return "", fmt.Errorf("invalid name")
	}

	isDir := forceDir || strings.HasSuffix(trimmed, "/") || strings.HasSuffix(trimmed, string(filepath.Separator))
	cleaned := strings.TrimRight(trimmed, "/"+string(filepath.Separator))
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "", fmt.Errorf("invalid name")
	}

	target := filepath.Join(baseDir, cleaned)
	if isDir {
		if err := os.MkdirAll(target, 0o755); err != nil {
			return "", err
		}
		return target, nil
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return target, nil
}

// RenamePath renames oldPath to newName within the same directory.
func RenamePath(oldPath, newName string) (string, error) {
	trimmed := strings.TrimSpace(newName)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return "", fmt.Errorf("invalid name")
	}
	if strings.ContainsAny(trimmed, "/\\") {
		return "", fmt.Errorf("name cannot contain path separators")
	}

	dir := filepath.Dir(oldPath)
	oldBase := filepath.Base(oldPath)
	if trimmed == oldBase {
		return oldPath, nil
	}

	newPath := filepath.Join(dir, trimmed)
	// Prevent overwriting an unrelated existing entry (allow case-only renames on case-insensitive FS).
	if !strings.EqualFold(oldBase, trimmed) {
		if _, err := os.Lstat(newPath); err == nil {
			return "", fmt.Errorf("%q already exists", trimmed)
		}
	}

	if err := os.Rename(oldPath, newPath); err != nil {
		return "", err
	}
	return newPath, nil
}

// RenameStemLen returns the rune index right before the file extension so inline
// rename places the cursor before ".ext". Directories and dotfiles without a
// secondary extension place the cursor at the end.
func RenameStemLen(name string, isDir bool) int {
	runes := []rune(name)
	if isDir {
		return len(runes)
	}
	dotIdx := -1
	for i := len(runes) - 1; i > 0; i-- {
		if runes[i] == '.' {
			dotIdx = i
			break
		}
	}
	if dotIdx <= 0 {
		return len(runes)
	}
	return dotIdx
}

// BulkRenameOp describes a single planned rename in a directory.
type BulkRenameOp struct {
	OldPath string
	NewPath string
}

// PlanBulkRenames validates edited filenames against entries and returns the list
// of rename operations to apply.
func PlanBulkRenames(dir string, entries []Entry, newNames []string) ([]BulkRenameOp, error) {
	if len(newNames) != len(entries) {
		return nil, fmt.Errorf("line count mismatch: expected %d lines, got %d", len(entries), len(newNames))
	}

	seen := make(map[string]struct{}, len(newNames))
	var ops []BulkRenameOp

	for i, raw := range newNames {
		name := strings.TrimSpace(raw)
		if name == "" || name == "." || name == ".." {
			return nil, fmt.Errorf("line %d: invalid name %q", i+1, raw)
		}
		if strings.ContainsAny(name, "/\\") {
			return nil, fmt.Errorf("line %d: name %q cannot contain path separators", i+1, name)
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("duplicate target name %q", name)
		}
		seen[key] = struct{}{}

		if name == entries[i].Name {
			continue
		}
		ops = append(ops, BulkRenameOp{
			OldPath: entries[i].Path,
			NewPath: filepath.Join(dir, name),
		})
	}
	return ops, nil
}

// ApplyBulkRenames executes ops in two phases using temporary intermediate names
// so cyclic renames (e.g. a.txt <-> b.txt) never collide or overwrite data.
func ApplyBulkRenames(ops []BulkRenameOp) error {
	if len(ops) == 0 {
		return nil
	}

	type staged struct {
		tmpPath string
		newPath string
	}
	stages := make([]staged, 0, len(ops))

	for i, op := range ops {
		dir := filepath.Dir(op.OldPath)
		tmpPath := filepath.Join(dir, fmt.Sprintf(".hummingbird-bulk-rename-%d-%d", os.Getpid(), i))
		for n := 0; ; n++ {
			candidate := tmpPath
			if n > 0 {
				candidate = fmt.Sprintf("%s-%d", tmpPath, n)
			}
			if _, err := os.Lstat(candidate); os.IsNotExist(err) {
				tmpPath = candidate
				break
			}
		}
		if err := os.Rename(op.OldPath, tmpPath); err != nil {
			return err
		}
		stages = append(stages, staged{tmpPath: tmpPath, newPath: op.NewPath})
	}

	for _, st := range stages {
		if err := os.Rename(st.tmpPath, st.newPath); err != nil {
			return err
		}
	}
	return nil
}

// ResolveEditor picks the editor command for bulk rename, matching hummingbird.sh precedence.
func ResolveEditor(cfgEditor string) string {
	for _, candidate := range []string{
		strings.TrimSpace(cfgEditor),
		strings.TrimSpace(os.Getenv("HUMMINGBIRD_EDITOR")),
		strings.TrimSpace(os.Getenv("EDITOR")),
	} {
		if candidate != "" {
			return candidate
		}
	}
	for _, fallback := range []string{"nvim", "vim", "vi"} {
		if _, err := exec.LookPath(fallback); err == nil {
			return fallback
		}
	}
	return ""
}
