package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSave_WithAnnotationsAndGit(t *testing.T) {
	// set up a temp git repo so gitCommitHash and gitDiff work
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)

	histDir := t.TempDir()
	p := Params{
		Annotations:    "## app/model.go:42 (+)\nneeds refactoring\n",
		Path:           gitRoot,
		Ref:            "HEAD~1",
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{"hello.txt"},
	}
	New(histDir).Save(p)

	// find the created file
	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)

	content := entries[0]
	assert.Contains(t, content, "# Review: ")
	assert.Contains(t, content, "path: "+gitRoot)
	assert.Contains(t, content, "refs: HEAD~1")
	assert.Contains(t, content, "commit: ")
	assert.Contains(t, content, "## Annotations")
	assert.Contains(t, content, "needs refactoring")
	assert.Contains(t, content, "## Diff")
	assert.Contains(t, content, "diff --git")
}

func TestSave_WithoutGit(t *testing.T) {
	histDir := t.TempDir()
	p := Params{
		Annotations: "## readme.md:10 (+)\nfix typo\n",
		Path:        "/some/project",
	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)

	content := entries[0]
	assert.Contains(t, content, "# Review: ")
	assert.Contains(t, content, "path: /some/project")
	assert.NotContains(t, content, "refs:")
	assert.NotContains(t, content, "commit:")
	assert.Contains(t, content, "## Annotations")
	assert.Contains(t, content, "fix typo")
	assert.NotContains(t, content, "## Diff")
}

func TestSave_StdinMode(t *testing.T) {
	histDir := t.TempDir()
	p := Params{
		Annotations: "## stdin:5 (+)\nnote\n",
		Path:        "stdin",
	}
	New(histDir).Save(p)

	// verify subdir is "stdin"
	entries, err := os.ReadDir(histDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "stdin-"+shortHash("stdin"), entries[0].Name())
}

func TestSave_EmptyAnnotations(t *testing.T) {
	histDir := t.TempDir()
	p := Params{Annotations: "", Path: "/some/project"}
	New(histDir).Save(p)

	// no files should be created
	entries, err := os.ReadDir(histDir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestSave_UnwritableDirectory(t *testing.T) {
	// use a path that cannot be created
	p := Params{
		Annotations: "## file.go:1 (+)\ncomment\n",
		Path:        "/some/project",
	}
	// should not panic
	New("/dev/null/impossible").Save(p)
}

func TestSave_StagedFlag(t *testing.T) {
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)

	// stage a change
	err := os.WriteFile(filepath.Join(gitRoot, "hello.txt"), []byte("modified\n"), 0o600)
	require.NoError(t, err)
	runGit(t, gitRoot, "add", "hello.txt")

	histDir := t.TempDir()
	p := Params{
		Annotations:    "## hello.txt:1 (+)\nstaged note\n",
		Path:           gitRoot,
		Staged:         true,
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{"hello.txt"},
	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0], "## Diff")
	assert.Contains(t, entries[0], "diff --git")
}

func TestHistoryDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := []struct {
		name string
		base string
		p    Params
		want string
	}{
		{name: "default base", p: Params{Path: "/u/joe/myrepo"}, want: home + "/.config/igit/history/myrepo-" + shortHash("/u/joe/myrepo")},
		{name: "custom base", base: "/tmp/hist", p: Params{Path: "/u/joe/myrepo"}, want: "/tmp/hist/myrepo-" + shortHash("/u/joe/myrepo")},
		{name: "same name elsewhere", base: "/tmp/hist", p: Params{Path: "/work/myrepo"}, want: "/tmp/hist/myrepo-" + shortHash("/work/myrepo")},
		{name: "home in the base", base: "~/hist", p: Params{Path: "/r"}, want: home + "/hist/r-" + shortHash("/r")},
		{name: "single file outside a repository", base: "/tmp/hist", p: Params{Path: "/d/docs/readme.md", SubDir: "docs"}, want: "/tmp/hist/docs-" + shortHash("/d/docs/readme.md")},
		{name: "no path", base: "/tmp/hist", want: "/tmp/hist/unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, New(tt.base).historyDir(tt.p))
		})
	}
}

func TestSave_NonGitSingleFile(t *testing.T) {
	// non-git --only mode: Path is the full file path, SubDir overrides the directory name.
	// The path: header should show the full file path, not just the parent directory.
	histDir := t.TempDir()
	p := Params{
		Annotations: "## note.md:10 (+)\nfix typo\n",
		Path:        "/tmp/note.md",
		SubDir:      "tmp",
	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)

	content := entries[0]
	assert.Contains(t, content, "path: /tmp/note.md", "header should show full file path")

	// verify subdir is the parent directory name, not the filename
	subdirs, err := os.ReadDir(histDir)
	require.NoError(t, err)
	require.Len(t, subdirs, 1)
	assert.Equal(t, "tmp-"+shortHash(p.Path), subdirs[0].Name(), "subdir should carry the parent directory name")
}

func TestSave_DiffOnlyAnnotatedFiles(t *testing.T) {
	// set up a git repo with two files but only annotate one - diff should contain only the annotated file
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot) // creates hello.txt with two commits

	// add a second file with changes
	require.NoError(t, os.WriteFile(filepath.Join(gitRoot, "other.txt"), []byte("other\n"), 0o600))
	runGit(t, gitRoot, "add", "other.txt")
	runGit(t, gitRoot, "commit", "-m", "add other")

	// modify both files
	require.NoError(t, os.WriteFile(filepath.Join(gitRoot, "hello.txt"), []byte("hello changed\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(gitRoot, "other.txt"), []byte("other changed\n"), 0o600))

	histDir := t.TempDir()
	p := Params{
		Annotations:    "## hello.txt:1 (+)\nonly this file annotated\n",
		Path:           gitRoot,
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{"hello.txt"}, // only hello.txt, not other.txt

	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	content := entries[0]
	assert.Contains(t, content, "## Diff")
	assert.Contains(t, content, "hello.txt")
	assert.NotContains(t, content, "other.txt", "diff should only contain annotated files")
}

func TestSave_FileLocationAndFormat(t *testing.T) {
	histDir := t.TempDir()
	p := Params{
		Annotations: "## file.go:1 (+)\nnote\n",
		Path:        "/Users/joe/myproject",
	}
	New(histDir).Save(p)

	// verify subdir is the repo basename and the hash of its path
	subdirs, err := os.ReadDir(histDir)
	require.NoError(t, err)
	require.Len(t, subdirs, 1)
	assert.Equal(t, "myproject-"+shortHash(p.Path), subdirs[0].Name())

	// one file per review scope: a working-tree review is "worktree.md"
	files, err := os.ReadDir(filepath.Join(histDir, subdirs[0].Name()))
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "worktree.md", files[0].Name())

	// verify header format precisely
	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	lines := strings.Split(entries[0], "\n")
	assert.True(t, strings.HasPrefix(lines[0], "# Review: "), "first line should be review header")
	assert.Equal(t, "path: /Users/joe/myproject", lines[1])
}

func TestSave_HeaderWithAllMetadata(t *testing.T) {
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)

	histDir := t.TempDir()
	p := Params{
		Annotations:    "## hello.txt:1 (+)\nnote\n",
		Path:           gitRoot,
		Ref:            "master..feature",
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{"hello.txt"},
	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	content := entries[0]

	// verify all header fields present and in order
	reviewIdx := strings.Index(content, "# Review: ")
	pathIdx := strings.Index(content, "path: ")
	refsIdx := strings.Index(content, "refs: master..feature")
	commitIdx := strings.Index(content, "commit: ")
	annotIdx := strings.Index(content, "## Annotations")

	assert.Greater(t, pathIdx, reviewIdx, "path should come after review header")
	assert.Greater(t, refsIdx, pathIdx, "refs should come after path")
	assert.Greater(t, commitIdx, refsIdx, "commit should come after refs")
	assert.Greater(t, annotIdx, commitIdx, "annotations should come after commit")
}

func TestSave_NoHistoryOnEmptyAnnotations(t *testing.T) {
	histDir := t.TempDir()
	// save with empty annotations, both calls pass empty string
	svc := New(histDir)
	svc.Save(Params{Annotations: "", Path: "/some/project"})
	svc.Save(Params{Annotations: "", Path: "/other/project"})

	entries, err := os.ReadDir(histDir)
	require.NoError(t, err)
	assert.Empty(t, entries, "no history files should be created for empty annotations")
}

func TestGitDiff_nothingToDiff(t *testing.T) {
	assert.Empty(t, gitDiff(Params{AnnotatedFiles: []string{"file.go"}}), "no repository")
	assert.Empty(t, gitDiff(Params{GitRoot: "/tmp"}), "no files")
	assert.Empty(t, gitDiff(Params{GitRoot: "/tmp", AnnotatedFiles: []string{"../x"}}), "no files inside")
}

func TestHeadCommit(t *testing.T) {
	assert.Empty(t, HeadCommit(""))
	assert.Empty(t, HeadCommit("/nonexistent"))
	assert.Empty(t, HeadCommit(t.TempDir()), "not a repository")

	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)
	assert.Regexp(t, `^[0-9a-f]{4,40}$`, HeadCommit(gitRoot))
}

func TestSave_ExternalFilesFilteredFromDiff(t *testing.T) {
	// set up a git repo, annotate both an in-repo file and an external file.
	// The external file should be filtered out, and the in-repo diff should still be captured.
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)

	// modify the in-repo file so there's a diff to capture
	require.NoError(t, os.WriteFile(filepath.Join(gitRoot, "hello.txt"), []byte("modified\n"), 0o600))

	histDir := t.TempDir()
	p := Params{
		Annotations:    "## hello.txt:1 (+)\nin-repo note\n## /tmp/ext.md:1 (+)\nexternal note\n",
		Path:           gitRoot,
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{"hello.txt", "/tmp/ext.md"}, // /tmp/ext.md is outside repo

	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	content := entries[0]
	assert.Contains(t, content, "## Diff", "diff section should be present for in-repo file")
	assert.Contains(t, content, "hello.txt", "diff should contain the in-repo file")
}

func TestSave_AllExternalFilesNoDiff(t *testing.T) {
	// when all annotated files are external, no diff section should appear
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)

	histDir := t.TempDir()
	p := Params{
		Annotations:    "## /tmp/ext.md:1 (+)\nnote\n",
		Path:           gitRoot,
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{"/tmp/ext.md"},
	}
	New(histDir).Save(p)

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	assert.NotContains(t, entries[0], "## Diff", "no diff section when all files are external")
	assert.Contains(t, entries[0], "## Annotations", "annotations should still be present")
}

func TestSave_FilenameIsTheScope(t *testing.T) {
	histDir := t.TempDir()
	New(histDir).Save(Params{Annotations: "## file.go:1 (+)\nnote\n", Path: "/myrepo", Ref: "origin/main..topic"})

	files, err := os.ReadDir(New(histDir).historyDir(Params{Path: "/myrepo"}))
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "ref-origin_main..topic-"+shortHash("origin/main..topic")+".md", files[0].Name())
}

func TestSave_FileModeAndCompleteContent(t *testing.T) {
	histDir := t.TempDir()
	annotations := "## readme.md:10 (+)\nfix typo\n"
	p := Params{Annotations: annotations, Path: "/some/project"}
	New(histDir).Save(p)

	dir := New(histDir).historyDir(p)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)

	fpath := filepath.Join(dir, files[0].Name())

	// atomic write must land a file with mode 0o600
	info, err := os.Stat(fpath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// content must be written completely - only the header timestamp varies
	data, err := os.ReadFile(fpath) //nolint:gosec // test helper reading from temp dir
	require.NoError(t, err)
	lines := strings.SplitN(string(data), "\n", 2)
	require.Len(t, lines, 2)
	assert.True(t, strings.HasPrefix(lines[0], "# Review: "), "first line should be review header")
	expectedRest := "path: /some/project\n\n## Annotations\n\n" + annotations
	assert.Equal(t, expectedRest, lines[1])

	// no leftover temp files from the atomic write
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "atomic write should leave no temp files behind")
}

// setupGitRepo creates a temp git repo with one commit containing hello.txt.
func setupGitRepo(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@test.com")
	runGit(t, dir, "config", "user.name", "Test")

	err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello\n"), 0o600)
	require.NoError(t, err)
	runGit(t, dir, "add", "hello.txt")
	runGit(t, dir, "commit", "-m", "initial")

	// add a second commit so HEAD~1 ref works
	err = os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o600)
	require.NoError(t, err)
	runGit(t, dir, "add", "hello.txt")
	runGit(t, dir, "commit", "-m", "update")
}

// runGit runs a git command in the given directory.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := newGitCmd(dir, args...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %s failed: %s", strings.Join(args, " "), string(out))
}

// newGitCmd creates an exec.Cmd for git in the given directory.
func newGitCmd(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...) //nolint:gosec // test helper with controlled inputs
	cmd.Dir = dir

	return cmd
}

// readHistoryFiles walks the history directory and returns file contents.
func readHistoryFiles(t *testing.T, histDir string) []string {
	t.Helper()
	var contents []string
	err := filepath.Walk(histDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if !info.IsDir() && strings.HasSuffix(path, ".md") {
			data, readErr := os.ReadFile(path) //nolint:gosec // test helper reading from temp dir
			require.NoError(t, readErr)
			contents = append(contents, string(data))
		}

		return nil
	})
	require.NoError(t, err)

	return contents
}

func TestSave_DiffUsesLiteralPathspec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("filenames containing ':' are not valid on windows")
	}

	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)

	// ":(top)hello.txt" is parsed as "hello.txt relative to the repo root" unless
	// git runs in literal-pathspec mode, so hello.txt is the decoy here
	magic := ":(top)hello.txt"
	err := os.WriteFile(filepath.Join(gitRoot, magic), []byte("magic\n"), 0o600)
	require.NoError(t, err)
	runGit(t, gitRoot, "add", "-A")
	runGit(t, gitRoot, "commit", "-m", "add magic-named file")

	err = os.WriteFile(filepath.Join(gitRoot, magic), []byte("magic changed\n"), 0o600)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(gitRoot, "hello.txt"), []byte("decoy changed\n"), 0o600)
	require.NoError(t, err)

	histDir := t.TempDir()
	New(histDir).Save(Params{
		Annotations:    "## " + magic + ":1 (+)\nlook here\n",
		Path:           gitRoot,
		GitRoot:        gitRoot,
		AnnotatedFiles: []string{magic},
	})

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0], "magic changed")
	assert.NotContains(t, entries[0], "decoy changed")
}

func TestSave_NamedCommitWinsOverHead(t *testing.T) {
	gitRoot := t.TempDir()
	setupGitRepo(t, gitRoot)
	histDir := t.TempDir()
	New(histDir).Save(Params{
		Annotations: "## a.go:1 (+)\nnote\n",
		Path:        gitRoot,
		GitRoot:     gitRoot,
		PR:          4,
		Commit:      "abc1234",
	})

	entries := readHistoryFiles(t, histDir)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0], "commit: abc1234")
}

func TestScopeName_requestKinds(t *testing.T) {
	assert.Equal(t, "pr-7", ScopeName(Params{PR: 7}), "empty kind keeps the pull request prefix")
	assert.Equal(t, "pr-7", ScopeName(Params{PR: 7, PRKind: "pr"}))
	assert.Equal(t, "mr-7", ScopeName(Params{PR: 7, PRKind: "mr"}))
}

func TestHistory_sameNamedRepositoriesAreApart(t *testing.T) {
	svc := New(t.TempDir())
	one, two := Params{Path: "/work/api"}, Params{Path: "/home/api"}

	saved := one
	saved.Annotations = "## a.go:1 (+)\nonly in work\n"
	svc.Save(saved)

	entries, err := svc.List(two)
	require.NoError(t, err)
	assert.Empty(t, entries)

	svc.Save(two) // clearing one must not clear the other
	entries, err = svc.List(one)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

// writeLegacyEntry puts an entry where versions without the path hash kept it.
func writeLegacyEntry(t *testing.T, base, dir, name, header, comment string) string {
	t.Helper()
	file := filepath.Join(base, dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	body := "# Review: 2026-09-19 11:46:05\n" + header + "\n\n## Annotations\n\n## a.go:1 (+)\n" + comment + "\n"
	require.NoError(t, os.WriteFile(file, []byte(body), 0o600))

	return file
}

func TestHistory_legacyLocation(t *testing.T) {
	base := t.TempDir()
	svc := New(base)
	p := Params{Path: "/work/api", Ref: "origin/main"}
	mine := writeLegacyEntry(t, base, "api", "ref-origin_main.md", "path: /work/api\nrefs: origin/main", "mine")
	other := writeLegacyEntry(t, base, "api", "worktree.md", "path: /home/api", "other")

	entries, err := svc.List(p)
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the entry of this path is offered")
	assert.Equal(t, ScopeName(p), entries[0].Scope, "the scope follows the recorded ref, not the old file name")
	assert.Equal(t, "mine", entries[0].Records[0].Comment)

	saved := p
	saved.Annotations = "## a.go:1 (+)\nnewer\n"
	svc.Save(saved)
	assert.FileExists(t, mine, "an old file is not deleted by a save")
	entries, err = svc.List(p)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "newer", entries[0].Records[0].Comment)

	svc.Save(p) // the review ended without annotations
	assert.NoFileExists(t, mine, "or it would come back with the next --resume")
	assert.FileExists(t, other)
}

func TestHistory_globCharactersInTheDirectory(t *testing.T) {
	svc := New(filepath.Join(t.TempDir(), "h[1"))
	svc.MaxEntries = 1
	p := Params{Path: "/work/app[x]"}
	for _, ref := range []string{"a", "b"} {
		saved := p
		saved.Ref = ref
		saved.Annotations = "## a.go:1 (+)\nx\n"
		svc.Save(saved)
	}

	entries, err := svc.List(p)
	require.NoError(t, err)
	require.Len(t, entries, 1, "listed and pruned")
	assert.Equal(t, "b", entries[0].Ref)
}

func TestHistory_lastReviewed(t *testing.T) {
	svc := New(t.TempDir())
	p := Params{Path: "/work/api", PR: 7, PRKind: "pr"}
	assert.Empty(t, svc.LastReviewed(p))

	svc.MarkReviewed(p, "abc123")
	svc.Save(p) // the posted annotations are cleared, the mark stays
	assert.Equal(t, "abc123", svc.LastReviewed(p))

	p.PR = 8
	assert.Empty(t, svc.LastReviewed(p))

	entries, err := svc.List(p)
	require.NoError(t, err)
	assert.Empty(t, entries, "a mark is not a saved review")
}
