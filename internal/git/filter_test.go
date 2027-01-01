package git_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/git/mocks"
)

func TestFilterSource_include_ChangedFiles(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{
				{Path: "cmd/main.go"}, {Path: "src/app.go"}, {Path: "src/lib/util.go"},
				{Path: "vendor/lib.go"}, {Path: "ui/mocks/m.go"},
			}, nil
		},
	}
	f := git.NewFilterSource(inner, []string{"src"}, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "src/app.go"}, {Path: "src/lib/util.go"}}, files)
}

func TestFilterSource_include_ChangedFiles_multiplePrefixes(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{
				{Path: "cmd/main.go"}, {Path: "src/app.go"}, {Path: "pkg/util.go"},
				{Path: "vendor/lib.go"},
			}, nil
		},
	}
	f := git.NewFilterSource(inner, []string{"src", "pkg"}, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "src/app.go"}, {Path: "pkg/util.go"}}, files)
}

func TestFilterSource_include_ChangedFiles_noneMatch(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "vendor/a.go"}, {Path: "vendor/b.go"}}, nil
		},
	}
	f := git.NewFilterSource(inner, []string{"src"}, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Empty(t, files)
}

func TestFilterSource_include_ChangedFiles_exactMatch(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "Makefile"}, {Path: "src/app.go"}}, nil
		},
	}
	f := git.NewFilterSource(inner, []string{"Makefile"}, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "Makefile"}}, files)
}

func TestFilterSource_ChangedFiles_innerError(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return nil, errors.New("git failed") },
	}
	f := git.NewFilterSource(inner, []string{"src"}, nil)

	_, err := f.ChangedFiles("", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "path filter, changed files")
	assert.Contains(t, err.Error(), "git failed")
}

func TestFilterSource_include_ChangedFiles_prefixNormalization(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "src/app.go"}, {Path: "vendor/lib.go"}}, nil
		},
	}
	f := git.NewFilterSource(inner, []string{" src/ ", "", "  "}, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "src/app.go"}}, files)
}

func TestFilterSource_include_ChangedFiles_allPrefixesEmpty(t *testing.T) {
	expected := []git.FileEntry{{Path: "src/app.go"}, {Path: "vendor/lib.go"}}
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) { return expected, nil },
	}
	f := git.NewFilterSource(inner, []string{"", " ", "  "}, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, expected, files, "all prefixes normalized to empty should be a no-op")
}

func TestFilterSource_FileDiff_passthrough(t *testing.T) {
	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "line1", ChangeType: git.ChangeContext},
		{OldNum: 2, NewNum: 2, Content: "line2", ChangeType: git.ChangeContext},
	}
	inner := &mocks.DiffSourceMock{
		FileDiffFunc: func(git.FileDiffRequest) ([]git.DiffLine, error) { return lines, nil },
	}
	f := git.NewFilterSource(inner, []string{"src"}, nil)

	// even a file NOT matching include prefix is passed through - filtering is only at file list level
	result, err := f.FileDiff(git.FileDiffRequest{Path: "vendor/foo.go"})
	require.NoError(t, err)
	assert.Equal(t, lines, result)
}

func TestFilterSource_FileDiff_innerError(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		FileDiffFunc: func(git.FileDiffRequest) ([]git.DiffLine, error) { return nil, errors.New("read failed") },
	}
	f := git.NewFilterSource(inner, []string{"src"}, nil)

	_, err := f.FileDiff(git.FileDiffRequest{Path: "foo.go"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "path filter, file diff foo.go")
	assert.Contains(t, err.Error(), "read failed")
}

func TestFilterSource_FileDiff_passesContextLinesThrough(t *testing.T) {
	tests := []struct {
		name    string
		context int
	}{
		{name: "full context (zero)", context: 0},
		{name: "small context", context: 5},
		{name: "full-file sentinel", context: 1000000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotContext int
			inner := &mocks.DiffSourceMock{
				FileDiffFunc: func(req git.FileDiffRequest) ([]git.DiffLine, error) {
					gotContext = req.ContextLines

					return nil, nil
				},
			}
			f := git.NewFilterSource(inner, []string{"src"}, nil)
			_, err := f.FileDiff(git.FileDiffRequest{Path: "foo.go", ContextLines: tt.context})
			require.NoError(t, err)
			assert.Equal(t, tt.context, gotContext)
		})
	}
}

func TestFilterSource_exclude_ChangedFiles(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{
				{Path: "cmd/main.go"}, {Path: "vendor/lib.go"}, {Path: "diff/diff.go"},
				{Path: "vendor/pkg/x.go"}, {Path: "ui/mocks/m.go"},
			}, nil
		},
	}
	f := git.NewFilterSource(inner, nil, []string{"vendor", "ui/mocks"})

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "cmd/main.go"}, {Path: "diff/diff.go"}}, files)
}

func TestFilterSource_exclude_ChangedFiles_noExcludes(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "a.go"}, {Path: "b.go"}}, nil
		},
	}
	f := git.NewFilterSource(inner, nil, nil)

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "a.go"}, {Path: "b.go"}}, files)
}

func TestFilterSource_exclude_ChangedFiles_allExcluded(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "vendor/a.go"}, {Path: "vendor/b.go"}}, nil
		},
	}
	f := git.NewFilterSource(inner, nil, []string{"vendor"})

	files, err := f.ChangedFiles("", false)
	require.NoError(t, err)
	assert.Empty(t, files)
}

func TestFilterSource_includeAndExclude(t *testing.T) {
	inner := &mocks.DiffSourceMock{
		ChangedFilesFunc: func(string, bool) ([]git.FileEntry, error) {
			return []git.FileEntry{{Path: "src/app.go"}, {Path: "src/vendor/lib.go"}, {Path: "pkg/util.go"}}, nil
		},
	}

	files, err := git.NewFilterSource(inner, []string{"src"}, []string{"src/vendor"}).ChangedFiles("", false)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "src/app.go"}}, files)
}
