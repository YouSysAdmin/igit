package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAtomicWriteFile(t *testing.T) {
	readFile := func(t *testing.T, path string) string {
		t.Helper()
		data, err := os.ReadFile(path) //nolint:gosec // test helper reads from temp dir
		require.NoError(t, err)

		return string(data)
	}

	t.Run("writes new file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "test.txt")
		require.NoError(t, AtomicWriteFile(path, []byte("hello")))
		assert.Equal(t, "hello", readFile(t, path))
	})

	t.Run("overwrites existing file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "test.txt")
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
		require.NoError(t, AtomicWriteFile(path, []byte("new")))
		assert.Equal(t, "new", readFile(t, path))
	})

	t.Run("writes empty file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "empty.txt")
		require.NoError(t, AtomicWriteFile(path, []byte{}))
		assert.Empty(t, readFile(t, path))
	})

	t.Run("fails on nonexistent directory", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "no-such-dir", "file.txt")
		err := AtomicWriteFile(path, []byte("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "creating temp file")
	})

	t.Run("no temp file left on success", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "clean.txt")
		require.NoError(t, AtomicWriteFile(path, []byte("data")))
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 1, "only the target file should remain")
		assert.Equal(t, "clean.txt", entries[0].Name())
	})

	t.Run("cleans path", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "sub", "..", "clean.txt")
		require.NoError(t, AtomicWriteFile(path, []byte("ok")))
		assert.Equal(t, "ok", readFile(t, filepath.Join(dir, "clean.txt")))
	})

	t.Run("fails when target is a directory", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "occupied")
		require.NoError(t, os.Mkdir(path, 0o750))
		err := AtomicWriteFile(path, []byte("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "renaming temp file")
		// verify no temp files leaked
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 1, "only the original directory should remain")
	})

	t.Run("removes temp file when write fails", func(t *testing.T) {
		dir := t.TempDir()
		tmp := filepath.Join(dir, "target.txt.tmp-1")
		require.NoError(t, os.WriteFile(tmp, nil, 0o600))
		f := &tempFileMock{
			WriteFunc: func([]byte) (int, error) { return 0, errors.New("disk full") },
			CloseFunc: func() error { return nil },
		}
		err := commitTemp(f, tmp, filepath.Join(dir, "target.txt"), []byte("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "writing temp file")
		assert.Len(t, f.CloseCalls(), 1)
		assert.NoFileExists(t, tmp)
		assert.NoFileExists(t, filepath.Join(dir, "target.txt"))
	})

	t.Run("removes temp file when close fails", func(t *testing.T) {
		dir := t.TempDir()
		tmp := filepath.Join(dir, "target.txt.tmp-1")
		require.NoError(t, os.WriteFile(tmp, nil, 0o600))
		f := &tempFileMock{
			WriteFunc: func(p []byte) (int, error) { return len(p), nil },
			SyncFunc:  func() error { return nil },
			CloseFunc: func() error { return errors.New("io error") },
		}
		err := commitTemp(f, tmp, filepath.Join(dir, "target.txt"), []byte("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "closing temp file")
		assert.NoFileExists(t, tmp)
		assert.NoFileExists(t, filepath.Join(dir, "target.txt"))
	})

	t.Run("removes temp file when flush fails", func(t *testing.T) {
		dir := t.TempDir()
		tmp := filepath.Join(dir, "target.txt.tmp-1")
		require.NoError(t, os.WriteFile(tmp, nil, 0o600))
		f := &tempFileMock{
			WriteFunc: func(p []byte) (int, error) { return len(p), nil },
			SyncFunc:  func() error { return errors.New("io error") },
			CloseFunc: func() error { return nil },
		}
		err := commitTemp(f, tmp, filepath.Join(dir, "target.txt"), []byte("data"))
		require.ErrorContains(t, err, "flushing temp file")
		assert.Len(t, f.CloseCalls(), 1)
		assert.NoFileExists(t, tmp)
		assert.NoFileExists(t, filepath.Join(dir, "target.txt"))
	})

	t.Run("keeps the mode of an existing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
		require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // the mode under test
		require.NoError(t, AtomicWriteFile(path, []byte("new")))
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	})

	t.Run("writes through symlinks", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dir, "dotfiles"), 0o750))
		for _, name := range []string{"existing", "missing"} {
			target := filepath.Join(dir, "dotfiles", name)
			if name == "existing" {
				require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
			}

			link := filepath.Join(dir, name)
			require.NoError(t, os.Symlink(filepath.Join("dotfiles", name), link))
			require.NoError(t, AtomicWriteFile(link, []byte("new")))
			assert.Equal(t, "new", readFile(t, target), name)

			info, err := os.Lstat(link)
			require.NoError(t, err)
			assert.Equal(t, os.ModeSymlink, info.Mode().Type(), name)
		}
	})

	t.Run("writes to a device", func(t *testing.T) {
		require.NoError(t, AtomicWriteFile(os.DevNull, []byte("data")))
	})

	t.Run("fails when directory becomes read-only before write", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "ro")
		require.NoError(t, os.Mkdir(sub, 0o750))
		// pre-create a file so rename target exists
		path := filepath.Join(sub, "target.txt")
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
		// make directory read-only so CreateTemp fails
		require.NoError(t, os.Chmod(sub, 0o555))       //nolint:gosec // intentional read-only for test
		t.Cleanup(func() { _ = os.Chmod(sub, 0o750) }) //nolint:gosec // restore perms for cleanup
		err := AtomicWriteFile(path, []byte("new"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "creating temp file")
		// original file untouched
		assert.Equal(t, "old", readFile(t, path))
	})
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	assert.Equal(t, filepath.Join(home, "notes", "a.md"), ExpandHome("~/notes/a.md"))
	assert.Equal(t, home, ExpandHome("~"))
	assert.Equal(t, "/abs/path", ExpandHome("/abs/path"))
	assert.Equal(t, "rel/~x", ExpandHome("rel/~x"))
	assert.Equal(t, "~user/x", ExpandHome("~user/x"))
}

func TestWriteTemp(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	path, err := WriteTemp("igit-*.txt", []byte("body"))
	require.NoError(t, err)

	data, err := os.ReadFile(path) //nolint:gosec // path comes from WriteTemp
	require.NoError(t, err)
	assert.Equal(t, "body", string(data))
}

func TestRelInside(t *testing.T) {
	tests := []struct {
		path, want string
		ok         bool
	}{
		{path: "a/b.go", want: "a/b.go", ok: true},
		{path: "/repo/a.go", want: "a.go", ok: true},
		{path: "..cfg", want: "..cfg", ok: true},
		{path: "/repo", want: ".", ok: true},
		{path: "../x"},
		{path: "/repo-other/x"},
	}
	for _, tc := range tests {
		got, ok := RelInside("/repo", tc.path)
		assert.Equal(t, tc.ok, ok, tc.path)
		assert.Equal(t, tc.want, got, tc.path)
	}
}

func TestConfigPath(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	assert.Equal(t, "/home/someone/.config/igit/themes", ConfigPath("themes"))
}

func TestSaveFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, SaveFile("~/new/dir/a.md", []byte("x")))
	assert.FileExists(t, filepath.Join(home, "new", "dir", "a.md"))

	require.NoError(t, os.WriteFile(filepath.Join(home, "file"), nil, 0o600))
	require.ErrorContains(t, SaveFile("~/file/a.md", nil), "create directory")
}

func TestIsStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	require.NoError(t, os.WriteFile(path, []byte("earlier\n"), 0o600))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.False(t, isStream(path, info))
	assert.True(t, isStream("/dev/stdout", info), "stdout appended to a file is not replaced")

	require.NoError(t, writeStream(path, []byte("new\n")))
	data, err := os.ReadFile(path) //nolint:gosec // test file in a temp dir
	require.NoError(t, err)
	assert.Equal(t, "earlier\nnew\n", string(data))
}
