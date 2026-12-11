package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// CopyPath recursively copies src (file, symlink, or directory) to dst.
func CopyPath(src, dst string) error {
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if absDst == absSrc || strings.HasPrefix(absDst, absSrc+string(filepath.Separator)) {
		return fmt.Errorf("cannot copy %q into itself", filepath.Base(absSrc))
	}

	info, err := os.Lstat(absSrc)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(absSrc)
		if err != nil {
			return err
		}
		return os.Symlink(target, absDst)
	}

	if info.IsDir() {
		if err := os.MkdirAll(absDst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(absSrc)
		if err != nil {
			return err
		}
		for _, de := range entries {
			if err := CopyPath(filepath.Join(absSrc, de.Name()), filepath.Join(absDst, de.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	return copyRegularFile(absSrc, absDst, info.Mode().Perm())
}

func copyRegularFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// MovePath moves src to dst, falling back to recursive copy + remove across filesystems.
func MovePath(src, dst string) error {
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if absDst == absSrc {
		return nil
	}
	if strings.HasPrefix(absDst, absSrc+string(filepath.Separator)) {
		return fmt.Errorf("cannot move %q into itself", filepath.Base(absSrc))
	}
	if err := os.Rename(absSrc, absDst); err == nil {
		return nil
	}
	if err := CopyPath(absSrc, absDst); err != nil {
		return err
	}
	return os.RemoveAll(absSrc)
}

// UniqueDestPath generates a non-colliding destination path in dir, e.g. "foo (copy).txt".
func UniqueDestPath(dir, name string) string {
	return uniqueDestPath(dir, name, false)
}

func uniqueDestPath(dir, name string, isDir bool) string {
	ext := ""
	stem := name
	if !isDir {
		ext = filepath.Ext(name)
		stem = strings.TrimSuffix(name, ext)
	}
	candidate := filepath.Join(dir, name)
	if _, err := os.Lstat(candidate); os.IsNotExist(err) {
		return candidate
	}
	for i := 1; ; i++ {
		var suffix string
		if i == 1 {
			suffix = " (copy)"
		} else {
			suffix = fmt.Sprintf(" (copy %d)", i)
		}
		candidate = filepath.Join(dir, stem+suffix+ext)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

// DuplicatePath creates a collision-safe in-place copy of src (file, symlink, or directory)
// in the same parent directory without touching any clipboard state.
func DuplicatePath(src string) (string, error) {
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(absSrc)
	if err != nil {
		return "", err
	}
	isDir := info.IsDir() && info.Mode()&os.ModeSymlink == 0
	dst := uniqueDestPath(filepath.Dir(absSrc), filepath.Base(absSrc), isDir)
	if err := CopyPath(absSrc, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// IsSupportedArchive returns true for .zip, .tar.gz, and .tgz filenames.
func IsSupportedArchive(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".zip") ||
		strings.HasSuffix(lower, ".tar.gz") ||
		strings.HasSuffix(lower, ".tgz")
}

// CompressArchive creates a .zip or .tar.gz/.tgz archive at archivePath containing sources.
func CompressArchive(archivePath string, sources []string) error {
	if len(sources) == 0 {
		return fmt.Errorf("no sources to compress")
	}
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return compressZip(archivePath, sources)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return compressTarGz(archivePath, sources)
	default:
		return fmt.Errorf("unsupported archive format (use .zip or .tar.gz)")
	}
}

func compressZip(archivePath string, sources []string) error {
	out, err := os.Create(archivePath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)

	for _, src := range sources {
		baseParent := filepath.Dir(src)
		err := filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(baseParent, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if info.IsDir() {
				if rel != "." {
					_, err := zw.Create(rel + "/")
					return err
				}
				return nil
			}
			hdr, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			hdr.Name = rel
			hdr.Method = zip.Deflate
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(w, f)
			_ = f.Close()
			return copyErr
		})
		if err != nil {
			_ = zw.Close()
			_ = out.Close()
			return err
		}
	}

	if err := zw.Close(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func compressTarGz(archivePath string, sources []string) error {
	out, err := os.Create(archivePath)
	if err != nil {
		return err
	}
	gw := gzip.NewWriter(out)
	tw := tar.NewWriter(gw)

	for _, src := range sources {
		baseParent := filepath.Dir(src)
		err := filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(baseParent, path)
			if err != nil {
				return err
			}
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tw, f)
			_ = f.Close()
			return copyErr
		})
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			_ = out.Close()
			return err
		}
	}

	if err := tw.Close(); err != nil {
		_ = gw.Close()
		_ = out.Close()
		return err
	}
	if err := gw.Close(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// ExtractArchive extracts a .zip or .tar.gz/.tgz archive into destDir with Zip Slip protection.
func ExtractArchive(archivePath, destDir string) (int, error) {
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archivePath, destDir)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractTarGz(archivePath, destDir)
	default:
		return 0, fmt.Errorf("unsupported archive format")
	}
}

func safeJoinExtract(destDir, entryName string) (string, error) {
	cleanDest := filepath.Clean(destDir)
	target := filepath.Join(cleanDest, filepath.FromSlash(entryName))
	if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe archive path %q", entryName)
	}
	return target, nil
}

func extractZip(archivePath, destDir string) (int, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = zr.Close() }()

	count := 0
	for _, f := range zr.File {
		target, err := safeJoinExtract(destDir, f.Name)
		if err != nil {
			return count, err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return count, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return count, err
		}
		rc, err := f.Open()
		if err != nil {
			return count, err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode().Perm())
		if err != nil {
			_ = rc.Close()
			return count, err
		}
		_, copyErr := io.Copy(out, rc)
		_ = rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return count, copyErr
		}
		if closeErr != nil {
			return count, closeErr
		}
		count++
	}
	return count, nil
}

func extractTarGz(archivePath, destDir string) (int, error) {
	in, err := os.Open(archivePath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()

	gr, err := gzip.NewReader(in)
	if err != nil {
		return 0, err
	}
	defer func() { _ = gr.Close() }()

	tr := tar.NewReader(gr)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return count, err
		}
		target, err := safeJoinExtract(destDir, hdr.Name)
		if err != nil {
			return count, err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return count, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return count, err
			}
			perm := os.FileMode(hdr.Mode).Perm()
			if perm == 0 {
				perm = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
			if err != nil {
				return count, err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return count, copyErr
			}
			if closeErr != nil {
				return count, closeErr
			}
			count++
		}
	}
	return count, nil
}

// undoAction records a reversible filesystem operation (rename, move, or trash).
type undoAction struct {
	description string
	pairs       []BulkRenameOp // OldPath = current location to move FROM, NewPath = original location to restore TO
}

func (u undoAction) apply() error {
	if len(u.pairs) == 0 {
		return nil
	}
	// Check if all pairs are in the same directory so we can use swap-safe two-phase ApplyBulkRenames.
	sameDir := true
	firstDir := filepath.Dir(u.pairs[0].OldPath)
	for _, p := range u.pairs {
		if filepath.Dir(p.OldPath) != firstDir || filepath.Dir(p.NewPath) != firstDir {
			sameDir = false
			break
		}
	}
	if sameDir {
		return ApplyBulkRenames(u.pairs)
	}
	for _, p := range u.pairs {
		if err := os.MkdirAll(filepath.Dir(p.NewPath), 0o755); err != nil {
			return err
		}
		if err := MovePath(p.OldPath, p.NewPath); err != nil {
			return err
		}
	}
	return nil
}
