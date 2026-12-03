package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// FS abstracts local and remote cloud filesystem operations.
type FS interface {
	List(dir string, showHidden bool) ([]Entry, error)
	Stat(target string) (Entry, error)
	Read(target string, maxBytes int64) ([]byte, error)
	Copy(src, dst string) error
	Move(src, dst string) error
	Delete(target string, isDir bool) error
	Mkdir(target string) error
	Parent(target string) string
}

// IsRemotePath returns true when p uses rclone remote syntax ("remote:path").
func IsRemotePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.HasPrefix(p, ".") {
		return false
	}
	idx := strings.Index(p, ":")
	if idx <= 1 {
		return false
	}
	remote := p[:idx]
	for _, r := range remote {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// SplitRemotePath splits "remote:a/b" into ("remote:", "a/b").
func SplitRemotePath(p string) (remotePrefix, rel string) {
	idx := strings.Index(p, ":")
	if idx < 0 {
		return "", p
	}
	return p[:idx+1], strings.TrimPrefix(p[idx+1:], "/")
}

// JoinRemotePath appends name to a remote directory path ("gdrive:" + "docs" -> "gdrive:docs").
func JoinRemotePath(dir, name string) string {
	prefix, rel := SplitRemotePath(dir)
	cleanName := strings.TrimPrefix(name, "/")
	if rel == "" {
		return prefix + cleanName
	}
	return prefix + strings.TrimSuffix(rel, "/") + "/" + cleanName
}

// ParentRemotePath returns the parent remote path, clamping at "remote:".
func ParentRemotePath(p string) string {
	prefix, rel := SplitRemotePath(p)
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return prefix
	}
	parent := path.Dir(rel)
	if parent == "." || parent == "/" {
		return prefix
	}
	return prefix + parent
}

// RemoteBaseName returns the leaf segment of a remote path (or the remote name at root).
func RemoteBaseName(p string) string {
	prefix, rel := SplitRemotePath(p)
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return strings.TrimSuffix(prefix, ":")
	}
	return path.Base(rel)
}

// LocalFS implements FS over the local OS filesystem.
type LocalFS struct{}

func (LocalFS) List(dir string, showHidden bool) ([]Entry, error) {
	return ReadDirEntries(dir, showHidden)
}

func (LocalFS) Stat(target string) (Entry, error) {
	info, err := os.Stat(target)
	if err != nil {
		return Entry{}, err
	}
	name := filepath.Base(target)
	ext := ""
	if !info.IsDir() {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	}
	return Entry{
		Name:         name,
		Path:         target,
		Ext:          ext,
		Size:         info.Size(),
		ModTime:      info.ModTime(),
		IsDir:        info.IsDir(),
		IsExecutable: !info.IsDir() && info.Mode()&0o111 != 0,
		IsHidden:     strings.HasPrefix(name, "."),
	}, nil
}

func (LocalFS) Read(target string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if maxBytes > 0 {
		return io.ReadAll(io.LimitReader(f, maxBytes))
	}
	return io.ReadAll(f)
}

func (LocalFS) Copy(src, dst string) error { return CopyPath(src, dst) }
func (LocalFS) Move(src, dst string) error { return MovePath(src, dst) }
func (LocalFS) Delete(target string, _ bool) error {
	return MoveToTrash(target)
}
func (LocalFS) Mkdir(target string) error  { return os.MkdirAll(target, 0o755) }
func (LocalFS) Parent(target string) string { return ParentDir(target) }

// RcloneFS implements FS by shelling out to the rclone CLI (with injectable runner for tests).
type RcloneFS struct {
	runner func(args ...string) ([]byte, error)
}

func NewRcloneFS() *RcloneFS {
	return &RcloneFS{}
}

func (r *RcloneFS) exec(args ...string) ([]byte, error) {
	if r.runner != nil {
		return r.runner(args...)
	}
	rclonePath, err := exec.LookPath("rclone")
	if err != nil {
		return nil, fmt.Errorf("rclone is not installed (install via brew install rclone)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rclonePath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return nil, fmt.Errorf("rclone %s: %s", args[0], msg)
		}
		return nil, err
	}
	return out, nil
}

// ListRemotes returns configured rclone remotes (e.g. ["gdrive:", "s3:"]).
func (r *RcloneFS) ListRemotes() ([]string, error) {
	out, err := r.exec("listremotes")
	if err != nil {
		return nil, err
	}
	var remotes []string
	for _, line := range strings.Split(string(out), "\n") {
		rem := strings.TrimSpace(line)
		if rem != "" && strings.HasSuffix(rem, ":") {
			remotes = append(remotes, rem)
		}
	}
	return remotes, nil
}

type rcloneJSONItem struct {
	Path    string `json:"Path"`
	Name    string `json:"Name"`
	Size    int64  `json:"Size"`
	ModTime string `json:"ModTime"`
	IsDir   bool   `json:"IsDir"`
}

func parseRcloneItem(parentDir string, item rcloneJSONItem) Entry {
	var modTime time.Time
	if item.ModTime != "" {
		if t, err := time.Parse(time.RFC3339Nano, item.ModTime); err == nil {
			modTime = t
		} else if t, err := time.Parse(time.RFC3339, item.ModTime); err == nil {
			modTime = t
		}
	}
	ext := ""
	if !item.IsDir {
		ext = strings.ToLower(strings.TrimPrefix(path.Ext(item.Name), "."))
	}
	size := item.Size
	if size < 0 {
		size = 0
	}
	return Entry{
		Name:        item.Name,
		Path:        JoinRemotePath(parentDir, item.Name),
		Ext:         ext,
		Size:        size,
		ModTime:     modTime,
		IsDir:       item.IsDir,
		IsHidden:    strings.HasPrefix(item.Name, "."),
		IsCloudOnly: !item.IsDir,
	}
}

func (r *RcloneFS) List(dir string, showHidden bool) ([]Entry, error) {
	out, err := r.exec("lsjson", "--no-mimetype", dir)
	if err != nil {
		return nil, err
	}
	var items []rcloneJSONItem
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, fmt.Errorf("failed to parse rclone output: %v", err)
	}
	entries := make([]Entry, 0, len(items))
	for _, it := range items {
		if !showHidden && strings.HasPrefix(it.Name, ".") {
			continue
		}
		entries = append(entries, parseRcloneItem(dir, it))
	}
	return entries, nil
}

func (r *RcloneFS) Stat(target string) (Entry, error) {
	out, err := r.exec("lsjson", "--stat", target)
	if err != nil {
		return Entry{}, err
	}
	var item rcloneJSONItem
	if err := json.Unmarshal(out, &item); err != nil {
		return Entry{}, err
	}
	return parseRcloneItem(ParentRemotePath(target), item), nil
}

func (r *RcloneFS) Read(target string, maxBytes int64) ([]byte, error) {
	if maxBytes > 0 {
		return r.exec("cat", "--count", fmt.Sprintf("%d", maxBytes), target)
	}
	return r.exec("cat", target)
}

func (r *RcloneFS) Copy(src, dst string) error {
	_, err := r.exec("copyto", src, dst)
	return err
}

func (r *RcloneFS) Move(src, dst string) error {
	_, err := r.exec("moveto", src, dst)
	return err
}

func (r *RcloneFS) Delete(target string, isDir bool) error {
	if isDir {
		_, err := r.exec("purge", target)
		return err
	}
	_, err := r.exec("deletefile", target)
	return err
}

func (r *RcloneFS) Mkdir(target string) error {
	_, err := r.exec("mkdir", target)
	return err
}

func (r *RcloneFS) Parent(target string) string {
	return ParentRemotePath(target)
}

// RouterFS routes operations between LocalFS and RcloneFS based on path syntax.
type RouterFS struct {
	Local  FS
	Remote *RcloneFS
}

func NewRouterFS(remote *RcloneFS) *RouterFS {
	if remote == nil {
		remote = NewRcloneFS()
	}
	return &RouterFS{Local: LocalFS{}, Remote: remote}
}

func (rf *RouterFS) List(dir string, showHidden bool) ([]Entry, error) {
	if IsRemotePath(dir) {
		return rf.Remote.List(dir, showHidden)
	}
	return rf.Local.List(dir, showHidden)
}

func (rf *RouterFS) Stat(target string) (Entry, error) {
	if IsRemotePath(target) {
		return rf.Remote.Stat(target)
	}
	return rf.Local.Stat(target)
}

func (rf *RouterFS) Read(target string, maxBytes int64) ([]byte, error) {
	if IsRemotePath(target) {
		return rf.Remote.Read(target, maxBytes)
	}
	return rf.Local.Read(target, maxBytes)
}

func (rf *RouterFS) Copy(src, dst string) error {
	if IsRemotePath(src) || IsRemotePath(dst) {
		return rf.Remote.Copy(src, dst)
	}
	return rf.Local.Copy(src, dst)
}

func (rf *RouterFS) Move(src, dst string) error {
	if IsRemotePath(src) || IsRemotePath(dst) {
		return rf.Remote.Move(src, dst)
	}
	return rf.Local.Move(src, dst)
}

func (rf *RouterFS) Delete(target string, isDir bool) error {
	if IsRemotePath(target) {
		return rf.Remote.Delete(target, isDir)
	}
	return rf.Local.Delete(target, isDir)
}

func (rf *RouterFS) Mkdir(target string) error {
	if IsRemotePath(target) {
		return rf.Remote.Mkdir(target)
	}
	return rf.Local.Mkdir(target)
}

func (rf *RouterFS) Parent(target string) string {
	if IsRemotePath(target) {
		return rf.Remote.Parent(target)
	}
	return rf.Local.Parent(target)
}

// DiscoverRclonePlaces returns configured rclone remotes as sidebar places.
func DiscoverRclonePlaces(rcloneFS *RcloneFS) []Place {
	if rcloneFS == nil {
		return nil
	}
	remotes, err := rcloneFS.ListRemotes()
	if err != nil || len(remotes) == 0 {
		return nil
	}
	places := make([]Place, 0, len(remotes))
	for _, rem := range remotes {
		places = append(places, Place{
			Label:   strings.TrimSuffix(rem, ":") + " ☁",
			Path:    rem,
			Section: "Remotes",
		})
	}
	return places
}
