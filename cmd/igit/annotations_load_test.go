package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/tui/mocks"
)

func writeTempAnnotations(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notes.md")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	return path
}

func TestParseArgs_AnnotationsFlag(t *testing.T) {
	opts, err := parseArgs(append(noConfigArgs(t), "--annotations", "/tmp/notes.md"))
	require.NoError(t, err)
	assert.Equal(t, "/tmp/notes.md", opts.Review.Annotations)
}

func TestParseArgs_AnnotationsDefaultEmpty(t *testing.T) {
	opts, err := parseArgs(noConfigArgs(t))
	require.NoError(t, err)
	assert.Empty(t, opts.Review.Annotations)
}

func TestPreloadAnnotations_FileNotFound(t *testing.T) {
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{}
	err := (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(filepath.Join(t.TempDir(), "missing.md"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open annotations file")
	assert.Equal(t, 0, store.Count())
}

func TestPreloadAnnotations_ParseError(t *testing.T) {
	path := writeTempAnnotations(t, "## bad header without parens\nbody\n")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return nil, nil },
	}
	err := (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse annotations")
}

func TestPreloadAnnotations_ChangedFilesError(t *testing.T) {
	path := writeTempAnnotations(t, "## a.go (file-level)\nhi\n")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return nil, errors.New("boom") },
	}
	err := (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resolve diff")
}

func TestPreloadAnnotations_DropsOrphans(t *testing.T) {
	body := "## a.go (file-level)\nfile-level note\n\n" +
		"## a.go:5 (+)\nline-add note\n\n" +
		"## a.go:99 (+)\notherwise valid file but bad line\n\n" +
		"## ghost.go (file-level)\nghost\n\n" +
		"## ghost.go:1 (+)\nghost line\n"
	path := writeTempAnnotations(t, body)

	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			assert.Equal(t, "a.go", req.Path)

			return []git.DiffLine{
				{OldNum: 0, NewNum: 5, Content: "added", ChangeType: git.ChangeAdd},
				{OldNum: 4, NewNum: 0, Content: "removed", ChangeType: git.ChangeRemove},
				{OldNum: 6, NewNum: 6, Content: "ctx", ChangeType: git.ChangeContext},
			}, nil
		},
	}
	warn := &bytes.Buffer{}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: warn}).loadFile(path))

	assert.Equal(t, 2, store.Count())
	all := store.All()
	require.Len(t, all["a.go"], 2)
	assert.Equal(t, 0, all["a.go"][0].Line) // file-level sorted first
	assert.Equal(t, 5, all["a.go"][1].Line)

	out := warn.String()
	assert.Contains(t, out, "a.go:99")
	assert.Contains(t, out, "ghost.go")
}

func TestPreloadAnnotations_RemovedLineMatchesOldNum(t *testing.T) {
	path := writeTempAnnotations(t, "## a.go:4 (-)\nremoved-line note\n")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
		FileDiffFunc: func(git.FileDiffRequest) ([]git.DiffLine, error) {
			return []git.DiffLine{
				{OldNum: 4, NewNum: 0, Content: "gone", ChangeType: git.ChangeRemove},
			}, nil
		},
	}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path))
	assert.Equal(t, 1, store.Count())
	assert.True(t, store.Has("a.go", 4, "-"))
}

func TestPreloadAnnotations_ContextMatchesNewNum(t *testing.T) {
	path := writeTempAnnotations(t, "## a.go:7 ( )\ncontext note\n")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
		FileDiffFunc: func(git.FileDiffRequest) ([]git.DiffLine, error) {
			return []git.DiffLine{
				{OldNum: 7, NewNum: 7, Content: "ctx", ChangeType: git.ChangeContext},
			}, nil
		},
	}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path))
	assert.True(t, store.Has("a.go", 7, " "))
}

func TestPreloadAnnotations_DuplicateLastWriteWins(t *testing.T) {
	path := writeTempAnnotations(t, "## a.go:5 (+)\nfirst\n\n## a.go:5 (+)\nsecond\n")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
		FileDiffFunc: func(git.FileDiffRequest) ([]git.DiffLine, error) {
			return []git.DiffLine{{NewNum: 5, ChangeType: git.ChangeAdd}}, nil
		},
	}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path))
	assert.Equal(t, 1, store.Count())
	got := store.Get("a.go")
	require.Len(t, got, 1)
	assert.Equal(t, "second", got[0].Comment)
}

func TestPreloadAnnotations_StagedOnlyAddedFile(t *testing.T) {
	// Mirrors ui.loadFiles + ui.resolveEmptyDiff: when ref=="" and !staged
	// and the unstaged set is empty, staged-only FileAdded entries surface in
	// the UI. Annotations saved from that startup path must round-trip.
	body := "## new.go (file-level)\nnote\n\n## new.go:2 (+)\nadd note\n"
	path := writeTempAnnotations(t, body)
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(_ string, staged bool) ([]git.FileEntry, error) {
			if staged {
				return []git.FileEntry{{Path: "new.go", Status: git.FileAdded}}, nil
			}

			return nil, nil
		},
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			assert.Equal(t, "new.go", req.Path)
			assert.True(t, req.Staged, "FileAdded with empty unstaged set must retry with --cached")

			return []git.DiffLine{
				{NewNum: 1, Content: "first", ChangeType: git.ChangeAdd},
				{NewNum: 2, Content: "second", ChangeType: git.ChangeAdd},
			}, nil
		},
	}
	warn := &bytes.Buffer{}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: warn}).loadFile(path))
	assert.Equal(t, 2, store.Count(), "warnings: %s", warn.String())
	assert.True(t, store.Has("new.go", 2, "+"))
}

func TestPreloadAnnotations_UntrackedFile(t *testing.T) {
	// Untracked files surface in the UI via the show-untracked toggle, not
	// source.ChangedFiles. Annotations saved against them must round-trip:
	// the file is folded into the known set via untrackedFn and its line set
	// is read from disk as all-added lines.
	dir := t.TempDir()
	filePath := filepath.Join(dir, "new.go")
	require.NoError(t, os.WriteFile(filePath, []byte("first\nsecond\nthird\n"), 0o600))

	body := "## new.go (file-level)\nfile note\n\n" +
		"## new.go:2 (+)\nline note\n\n" +
		"## new.go:99 (+)\nout-of-range\n"
	path := writeTempAnnotations(t, body)

	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return nil, nil },
	}
	untracked := func() ([]string, error) { return []string{"new.go"}, nil }

	warn := &bytes.Buffer{}
	require.NoError(t, (&preloader{store: store, source: r, untrackedFn: untracked, workDir: dir, warnOut: warn}).loadFile(path))

	assert.Equal(t, 2, store.Count(), "warnings: %s", warn.String())
	assert.True(t, store.Has("new.go", 0, ""), "file-level annotation must round-trip")
	assert.True(t, store.Has("new.go", 2, "+"), "line-2 annotation must match disk content")
	assert.Contains(t, warn.String(), "new.go:99")
}

func TestPreloadAnnotations_RenamedFileUsesRenameAwareDiff(t *testing.T) {
	// A renamed+edited file must have its rename origin threaded into FileDiff
	// so the line-set is the minimal rename-aware diff, not all-added. The
	// annotation on the genuinely edited line round-trips. A (+) annotation on
	// a line that is only context under the rename-aware diff is dropped.
	body := "## new.go:2 (+)\nedited line\n\n## new.go:1 (+)\ncontext under rename-aware diff\n"
	path := writeTempAnnotations(t, body)
	store := annot.NewStore()
	var gotReq git.FileDiffRequest
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "new.go", OldPath: "old.go", Status: git.FileRenamed}}, nil
		},
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			gotReq = req

			return []git.DiffLine{
				{OldNum: 1, NewNum: 1, Content: "first", ChangeType: git.ChangeContext},
				{OldNum: 0, NewNum: 2, Content: "TWO", ChangeType: git.ChangeAdd},
			}, nil
		},
	}
	warn := &bytes.Buffer{}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: warn}).loadFile(path))

	assert.Equal(t, "old.go", gotReq.OldPath, "FileDiff must receive the rename origin")
	assert.Equal(t, "new.go", gotReq.Path)
	assert.Equal(t, 1, store.Count(), "warnings: %s", warn.String())
	assert.True(t, store.Has("new.go", 2, "+"), "edited line annotation round-trips")
	assert.False(t, store.Has("new.go", 1, "+"), "context line is not an add in the rename-aware diff")
	assert.Contains(t, warn.String(), "new.go:1")
}

func TestPreloadAnnotations_UntrackedRenameUsesRenameAwareDiff(t *testing.T) {
	// An untracked rename (plain `mv old new`, new still untracked) must be folded
	// in via the rename detector so the per-file diff is rename-aware. Without it the
	// preloader reads new as all-added and drops the removed-line annotation.
	body := "## new.go:2 (-)\nremoved line\n"
	path := writeTempAnnotations(t, body)
	store := annot.NewStore()
	var gotReq git.FileDiffRequest
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "old.go", Status: git.FileDeleted}}, nil
		},
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			gotReq = req

			return []git.DiffLine{
				{OldNum: 1, NewNum: 1, Content: "one", ChangeType: git.ChangeContext},
				{OldNum: 2, NewNum: 0, Content: "two", ChangeType: git.ChangeRemove},
				{OldNum: 0, NewNum: 2, Content: "TWO", ChangeType: git.ChangeAdd},
			}, nil
		},
	}
	untracked := func() ([]string, error) { return []string{"new.go"}, nil }
	untrackedRenames := func([]string) ([]git.FileEntry, error) {
		return []git.FileEntry{{Path: "new.go", OldPath: "old.go", Status: git.FileRenamed}}, nil
	}
	warn := &bytes.Buffer{}
	require.NoError(t, (&preloader{store: store, source: r, untrackedFn: untracked, untrackedRenamesFn: untrackedRenames, warnOut: warn}).loadFile(path))

	assert.Equal(t, "old.go", gotReq.OldPath, "FileDiff must receive the rename origin")
	assert.Equal(t, "new.go", gotReq.Path)
	assert.Equal(t, 1, store.Count(), "removed-line annotation must round-trip, warnings: %s", warn.String())
	assert.True(t, store.Has("new.go", 2, "-"), "removed-line annotation matches the rename-aware diff")
	assert.Empty(t, warn.String())
}

func TestPreloadAnnotations_NonRenameHasEmptyOldPath(t *testing.T) {
	path := writeTempAnnotations(t, "## a.go:5 (+)\nadd note\n")
	store := annot.NewStore()
	var gotReq git.FileDiffRequest
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			gotReq = req

			return []git.DiffLine{{NewNum: 5, ChangeType: git.ChangeAdd}}, nil
		},
	}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path))
	assert.Empty(t, gotReq.OldPath, "non-rename entries carry no rename origin")
	assert.True(t, store.Has("a.go", 5, "+"))
}

func TestPreloadAnnotations_UntrackedListError(t *testing.T) {
	path := writeTempAnnotations(t, "## a.go (file-level)\nnote\n")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
	}
	untracked := func() ([]string, error) { return nil, errors.New("git boom") }

	warn := &bytes.Buffer{}
	require.NoError(t, (&preloader{store: store, source: r, untrackedFn: untracked, warnOut: warn}).loadFile(path))
	assert.Equal(t, 1, store.Count(), "tracked annotations survive when untracked listing fails")
	assert.Contains(t, warn.String(), "list untracked files")
}

func TestPreloadAnnotations_RejectsNonRegularFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("FIFO not portable")
	}

	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	store := annot.NewStore()
	r := &mocks.DiffSourceMock{}
	err := (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(fifo)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a regular file")
}

func TestPreloadAnnotations_RejectsOversizeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.md")
	// header + body that scrolls past the 1 MiB cap
	body := "## a.go:1 (+)\n" + strings.Repeat("x", maxAnnotationsFileSize+10) + "\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	store := annot.NewStore()
	r := &mocks.DiffSourceMock{}
	err := (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds")
}

func TestPreloadAnnotations_SanitizesCommentText(t *testing.T) {
	// Stray ANSI / CR-overwrite bytes in the source file must be stripped
	// before reaching Store.Add - the TUI source wraps comment text in
	// ANSI italic without a second pass.
	body := "## a.go:5 (+)\nrogue \x1b[31mred\x1b[0m and \rcr-overwrite\n"
	path := writeTempAnnotations(t, body)
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go", Status: git.FileModified}}, nil
		},
		FileDiffFunc: func(git.FileDiffRequest) ([]git.DiffLine, error) {
			return []git.DiffLine{{NewNum: 5, ChangeType: git.ChangeAdd}}, nil
		},
	}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path))
	got := store.Get("a.go")
	require.Len(t, got, 1)
	assert.NotContains(t, got[0].Comment, "\x1b")
	assert.NotContains(t, got[0].Comment, "\r")
	assert.Contains(t, got[0].Comment, "rogue red")
	assert.Contains(t, got[0].Comment, "cr-overwrite")
}

func TestPreloadAnnotations_EmptyFile(t *testing.T) {
	path := writeTempAnnotations(t, "")
	store := annot.NewStore()
	r := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return nil, nil },
	}
	require.NoError(t, (&preloader{store: store, source: r, warnOut: &bytes.Buffer{}}).loadFile(path))
	assert.Equal(t, 0, store.Count())
}

func TestPreloader_returnsWhatItCannotPlace(t *testing.T) {
	store := annot.NewStore()
	source := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go"}, {Path: "broken.go"}}, nil
		},
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			if req.Path == "broken.go" {
				return nil, errors.New("boom")
			}

			return []git.DiffLine{{NewNum: 5, ChangeType: git.ChangeAdd}}, nil
		},
	}
	gone := annot.Annotation{File: "gone.go", Line: 1, Type: "+", Comment: "a"}
	moved := annot.Annotation{File: "a.go", Line: 9, Type: "+", Comment: "b"}
	unread := annot.Annotation{File: "broken.go", Line: 1, Type: "+", Comment: "c"}
	here := annot.Annotation{File: "a.go", Line: 5, Type: "+", Comment: "d"}

	var warn bytes.Buffer
	p := &preloader{store: store, source: source, warnOut: &warn, origin: "/h/worktree.md", fate: "kept"}
	unplaced, err := p.load([]annot.Annotation{gone, moved, unread, here})
	require.NoError(t, err)
	assert.Equal(t, []annot.Annotation{gone, moved, unread}, unplaced)
	assert.Equal(t, []annot.Annotation{here}, store.Get("a.go"))
	assert.Contains(t, warn.String(), `warning: /h/worktree.md: file "gone.go" not in diff, kept`)
}

func TestPreloader_incrementalRequestRange(t *testing.T) {
	// line 2 was added before the last review: context since then, added in the
	// whole request. Line 3 is new either way.
	source := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return []git.FileEntry{{Path: "a.go"}}, nil },
		FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
			if req.Ref == "since..head" {
				return []git.DiffLine{
					{OldNum: 2, NewNum: 2, ChangeType: git.ChangeContext}, {NewNum: 3, ChangeType: git.ChangeAdd},
					{OldNum: 7, ChangeType: git.ChangeRemove},
				}, nil
			}

			return []git.DiffLine{{NewNum: 2, ChangeType: git.ChangeAdd}, {NewNum: 3, ChangeType: git.ChangeAdd}, {NewNum: 40, ChangeType: git.ChangeAdd}}, nil
		},
	}
	tests := []struct {
		name, view string
		line       int
		kind, want string // want empty means not placed
	}{
		{name: "incremental note in the full view", view: "base..head", line: 2, kind: " ", want: "+"},
		{name: "full note in the incremental view", view: "since..head", line: 2, kind: "+", want: " "},
		{name: "incremental note stays incremental", view: "since..head", line: 2, kind: " ", want: " "},
		{name: "removed since the last review", view: "since..head", line: 7, kind: "-", want: "-"},
		{name: "outside the incremental view", view: "since..head", line: 40, kind: "+", want: "+"},
		{name: "nowhere", view: "since..head", line: 99, kind: "+"},
		{name: "not a request", line: 2, kind: " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := annot.NewStore()
			p := &preloader{store: store, source: source, ref: "base..head", viewRef: tt.view, warnOut: &bytes.Buffer{}}
			unplaced, err := p.load([]annot.Annotation{{File: "a.go", Line: tt.line, Type: tt.kind, Comment: "x"}})
			require.NoError(t, err)
			if tt.want == "" {
				assert.Len(t, unplaced, 1)

				return
			}

			assert.True(t, store.Has("a.go", tt.line, tt.want))
		})
	}
}
