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

// newFileMode is what a file igit creates gets, its content is the user's own.
const newFileMode = 0o600

// tempFile is the open temp file AtomicWriteFile fills before renaming it into place.
// *os.File satisfies it.
type tempFile interface {
	io.Writer
	io.Closer
	Sync() error
}

// AtomicWriteFile writes data to a temp file and renames it into place,
// ensuring the write is atomic on POSIX filesystems. An existing file keeps its
// mode, and a symlink keeps pointing at the file that is rewritten. A device or
// a pipe ("/dev/stdout") cannot be replaced, it is written to.
func AtomicWriteFile(path string, data []byte) error {
	path = filepath.Clean(path)
	mode := os.FileMode(newFileMode)

	info, err := os.Stat(path)
	if err == nil {
		if isStream(path, info) {
			return writeStream(path, data)
		}

		mode = info.Mode().Perm()
	}

	path = linkTarget(path)
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}

	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())

		return fmt.Errorf("setting temp file mode: %w", err)
	}

	return commitTemp(f, f.Name(), path, data)
}

// SaveFile writes data to a path the user named: "~" is expanded and a missing
// parent directory is created before the atomic write.
func SaveFile(path string, data []byte) error {
	path = ExpandHome(path)
	if err := MkdirAllFor(path); err != nil {
		return err
	}

	return AtomicWriteFile(path, data)
}

// isStream reports whether path is written to rather than replaced. Under /dev
// even a regular file is one: /dev/stdout redirected with ">>" names a file
// whose earlier content must stay.
func isStream(path string, info os.FileInfo) bool {
	if info.IsDir() {
		return false
	}

	return !info.Mode().IsRegular() || strings.HasPrefix(path, "/dev/")
}

func writeStream(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0) //nolint:gosec // the user named the path
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()

		return fmt.Errorf("writing %s: %w", path, err)
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", path, err)
	}

	return nil
}

// linkTarget follows path to the file behind it, a link whose target does not
// exist yet included. A path that is no link is returned unchanged.
func linkTarget(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}

	target, err := os.Readlink(path)
	if err != nil {
		return path
	}

	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}

	return target
}

// commitTemp writes data through w, flushes it to disk, closes it and renames tmp over path.
// Without the flush a power loss after the rename can leave an empty file under the new name.
// The temp file is removed on every failure so a partial write never survives next to the target.
func commitTemp(w tempFile, tmp, path string, data []byte) error {
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		_ = os.Remove(tmp)

		return fmt.Errorf("writing temp file: %w", err)
	}

	if err := w.Sync(); err != nil {
		_ = w.Close()
		_ = os.Remove(tmp)

		return fmt.Errorf("flushing temp file: %w", err)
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
