// Package fsutil provides shared filesystem utilities.
package fsutil

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

//go:generate moq -out temp_file_moq_test.go -pkg fsutil -skip-ensure -fmt goimports . tempFile

// tempFile is the open temp file AtomicWriteFile fills before renaming it into place.
// *os.File satisfies it.
type tempFile interface {
	io.Writer
	io.Closer
}

// AtomicWriteFile writes data to a temp file and renames it into place,
// ensuring the write is atomic on POSIX filesystems.
func AtomicWriteFile(path string, data []byte) error {
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	return commitTemp(f, f.Name(), path, data)
}

// commitTemp writes data through w, closes it and renames tmp over path. The temp file is
// removed on every failure so a partial write never survives next to the target.
func commitTemp(w tempFile, tmp, path string, data []byte) error {
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("writing temp file: %w", err)
	}
	if err := w.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("closing temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("renaming temp file: %w", err)
	}
	return nil
}

// ExpandHome replaces a leading "~" or "~/" with the current user's home
// directory. Paths without that prefix, or when the home directory cannot be
// resolved, are returned unchanged.
func ExpandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

// MkdirAllFor creates the parent directory of path (mode 0o700) when missing.
func MkdirAllFor(path string) error {
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(path)), 0o700); err != nil {
		return fmt.Errorf("create directory for %s: %w", path, err)
	}
	return nil
}

// WriteTemp writes data to a new temp file named after pattern (see
// os.CreateTemp) and returns its path. The file is removed on every failure,
// on success the caller removes it.
func WriteTemp(pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())

		return "", fmt.Errorf("write temp file: %w", err)
	}

	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())

		return "", fmt.Errorf("close temp file: %w", err)
	}

	return f.Name(), nil
}

// RelInside returns path relative to root, and whether it stays inside it. A
// relative path is taken as relative to root. A name that merely starts with
// two dots ("..cfg") is inside. Symlinks are not resolved.
func RelInside(root, path string) (string, bool) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}

	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}

	return rel, true
}

// ConfigPath returns a path under the igit config directory (~/.config/igit),
// or an empty string when the home directory is unknown.
func ConfigPath(elem ...string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}

	return filepath.Join(append([]string{home, ".config", "igit"}, elem...)...)
}
