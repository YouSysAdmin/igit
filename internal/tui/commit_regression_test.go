package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/gitops"
	"github.com/yousysadmin/igit/internal/stageplan"
	"github.com/yousysadmin/igit/internal/tui/mocks"
	"github.com/yousysadmin/igit/internal/tui/sidepane"
	"github.com/yousysadmin/igit/internal/tui/style"
)

// newGitCommit builds a commit model over a real repository.
func newGitCommit(t *testing.T, dir string) *CommitModel {
	t.Helper()
	cfg := testCommitConfig()
	cfg.Repo = gitops.New(dir)
	c, err := NewCommitModel(*cfg)
	require.NoError(t, err)
	c.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	drainCommit(t, c, c.Init())

	return c
}

func typeText(c *CommitModel, text string) {
	for _, r := range text {
		c.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// worktreeFiles is a status of files with unstaged changes.
func worktreeFiles(paths ...string) gitops.Status {
	st := gitops.Status{Head: gitops.BranchHead{Name: "main", OID: "0123456789abcdef"}}
	for _, p := range paths {
		st.Files = append(st.Files, gitops.StatusEntry{Path: p, Index: gitops.Unmodified, Worktree: 'M'})
	}

	return st
}

func TestCommitModel_StashDropHitsTheSelectedStash(t *testing.T) {
	dir := e2eRepo(t)
	gitOutput(t, dir, "stash", "push", "-q", "-m", "OLD")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "whole.txt"), []byte("precious\n"), 0o600))
	c := newGitCommit(t, dir)
	press(t, c, "4")
	press(t, c, "1")

	// a stash made from another tab shifts the one the stash tab listed
	press(t, c, "S")
	press(t, c, "a")
	typeText(c, "NEW")
	press(t, c, "enter")
	press(t, c, "4")
	assert.Equal(t, 2, c.hist.stashes.Len(), "the tab lists the new stash")

	// and one made outside igit makes the drop fail instead of hitting it
	require.True(t, c.hist.stashes.SelectByKey(c.hist.stashes.Rows()[0].Key))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "whole.txt"), []byte("outside\n"), 0o600))
	gitOutput(t, dir, "stash", "push", "-q", "-m", "OUTSIDE")
	press(t, c, "d")
	press(t, c, "y")
	assert.Contains(t, c.View(), "no longer the selected stash")
	assert.Equal(t, 3, strings.Count(gitOutput(t, dir, "stash", "list"), "stash@"))
}

func TestCommitModel_StashFilesFollowTheEntryNotTheIndex(t *testing.T) {
	repo := newRepoMock(sampleStatus())
	entries := []gitops.StashEntry{{Index: 0, Hash: "s0", Message: "wip"}, {Index: 1, Hash: "s1", Message: "older"}}
	repo.StashesFunc = func(context.Context) ([]gitops.StashEntry, error) { return entries, nil }
	repo.StashDropFunc = func(context.Context, int, string) error {
		entries = []gitops.StashEntry{{Index: 0, Hash: "s1", Message: "older"}}

		return nil
	}
	repo.StashFilesFunc = func(_ context.Context, hash string) ([]git.FileEntry, error) {
		return []git.FileEntry{{Path: hash + ".go", Status: git.FileModified}}, nil
	}
	c := newTestCommit(t, repo)
	c.diff.diffSource = &fakeRenderer{}
	loadAll(t, c)
	for _, k := range []string{"4", "enter", "esc", "d", "y", "enter"} {
		press(t, c, k)
	}

	require.Len(t, repo.StashDropCalls(), 1)
	assert.Equal(t, "s0", repo.StashDropCalls()[0].Hash)
	row, ok := c.hist.files.Cursor()
	require.True(t, ok)
	assert.Equal(t, "s1.go", row.Key)
}

func TestCommitModel_DiscardKeepsTheLinesThatWereSelected(t *testing.T) {
	c := newSelectCommit(t)
	refresh := c.Refresh()
	press(t, c, "j")
	c.Update(keyRunes("d"))
	require.True(t, c.overlay.Active())
	shown := c.staging.raw

	// the refresh lands while the popup is open and shifts every line
	repo, ok := c.repo.(*mocks.RepoMock)
	require.True(t, ok)
	repo.StagingDiffFunc = func(context.Context, gitops.DiffSpec) (string, error) {
		return strings.Replace(twoBlockRaw, "@@ -1,5 +1,5 @@\n", "@@ -1,5 +1,6 @@\n+first\n", 1), nil
	}
	drainCommit(t, c, refresh)
	require.NotEqual(t, shown, c.staging.raw)
	press(t, c, "y")

	calls := repoOf(c).ApplyLinesCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, gitops.DiscardLines, calls[0].Req.Op)
	assert.Equal(t, shown, calls[0].Req.Raw)
}

func TestCommitModel_FlippedViewSurvivesALineOperation(t *testing.T) {
	repo := newRepoMock(sampleStatus())
	c := newTestCommit(t, repo)
	loadAll(t, c)
	require.True(t, c.list.SelectByKey("u:both.go"))
	drainCommit(t, c, c.loadDiffForCursor())
	for _, k := range []string{"enter", "I", "j", " "} {
		press(t, c, k)
	}

	require.Len(t, repo.ApplyLinesCalls(), 1)
	assert.Equal(t, gitops.UnstageLines, repo.ApplyLinesCalls()[0].Req.Op)
	assert.True(t, c.staging.spec.Cached, "the staged side stays on screen")

	// the row of the other section shows its own side
	press(t, c, "I")
	press(t, c, "I")
	require.True(t, c.list.SelectByKey("s:both.go"))
	drainCommit(t, c, c.loadDiffForCursor())
	assert.True(t, c.staging.spec.Cached)
	require.True(t, c.list.SelectByKey("u:both.go"))
	drainCommit(t, c, c.loadDiffForCursor())
	assert.False(t, c.staging.spec.Cached)
}

func TestCommitModel_LateLoadsDoNotReplaceThePane(t *testing.T) {
	tests := []struct {
		name string
		late func(t *testing.T, c *CommitModel) tea.Cmd // starts the slow load
		next []string
	}{
		{"entry diff after leaving the log", func(t *testing.T, c *CommitModel) tea.Cmd {
			press(t, c, "3")

			return c.loadDiffForHistoryCursor()
		}, []string{"1"}},
		{"file diff after switching to the branches", func(_ *testing.T, c *CommitModel) tea.Cmd {
			return c.loadDiffForCursor()
		}, []string{"2"}},
		{"file list after leaving the detail view", func(t *testing.T, c *CommitModel) tea.Cmd {
			press(t, c, "3")

			return c.Update(tea.KeyMsg{Type: tea.KeyEnter})
		}, []string{"esc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCommit(t, newRepoMock(sampleStatus()))
			c.diff.diffSource = &fakeRenderer{}
			loadAll(t, c)
			cmd := tt.late(t, c)
			require.NotNil(t, cmd)
			late := cmd()
			for _, k := range tt.next {
				press(t, c, k)
			}

			shown := c.diff.file.name
			drainCommit(t, c, c.Update(late))
			assert.Equal(t, shown, c.diff.file.name)
		})
	}
}

func TestCommitModel_KeysOfAnotherTabExplainThemselves(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	c.editor = &pathEditor{}
	loadAll(t, c)
	require.True(t, c.list.SelectByKey("u:both.go"))
	press(t, c, "2")
	press(t, c, "j") // a branch that could be a target

	for _, tab := range []string{"3", "4"} {
		press(t, c, tab)
		for _, k := range []string{"g", "o", "m", "r", "U"} {
			press(t, c, k)
			assert.False(t, c.overlay.Active(), "%s on tab %s", k, tab)
			assert.Contains(t, c.hint, "works on the branches tab")
		}

		shown := c.diff.file.name
		press(t, c, "I")
		assert.Equal(t, shown, c.diff.file.name)
		assert.Contains(t, c.hint, "Files tab")
		press(t, c, "e")
		assert.Contains(t, c.hint, "no file selected")
	}
}

func TestCommitModel_MergeRefusedWhileAnotherIsUnfinished(t *testing.T) {
	c := newTestCommit(t, newRepoMock(mergingStatus()))
	loadAll(t, c)
	press(t, c, "2")
	press(t, c, "j")
	press(t, c, "m")
	assert.False(t, c.overlay.Active())
	assert.Contains(t, c.hint, "finish or abort")
}

// pathEditor records the path it is asked to open.
type pathEditor struct {
	ExternalEditor

	path string
}

func (e *pathEditor) SourceCommand(path string, _ int) (*exec.Cmd, error) {
	e.path = path

	return exec.Command("true"), nil
}

func TestCommitModel_EditorOpensTheFileOfTheCommit(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	ed := &pathEditor{}
	c.editor = ed
	c.repoRoot = ""
	c.diff.diffSource = &fakeRenderer{}
	var launched *exec.Cmd
	c.run = captureRunner(&launched)
	loadAll(t, c)
	press(t, c, "3")
	press(t, c, "enter")
	press(t, c, "j")
	press(t, c, "e")
	assert.Equal(t, "b.go", ed.path)
}

func TestCommitModel_RejectedCommitKeepsTheMessage(t *testing.T) {
	var runErr error
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	c.run = func(_ *exec.Cmd, done func(error) tea.Msg) tea.Cmd { return func() tea.Msg { return done(runErr) } }
	loadAll(t, c)

	runErr = errors.New("exit status 1")
	press(t, c, "c")
	typeText(c, "my long message")
	press(t, c, "enter")
	c.overlay.Close()
	press(t, c, "c")
	assert.Contains(t, c.View(), "my long message")

	runErr = nil
	press(t, c, "enter")
	press(t, c, "c")
	assert.NotContains(t, c.View(), "my long message", "a recorded message is not offered again")
	press(t, c, "esc")

	// an amend message is offered only for the commit it was written for
	c.draft = commitDraft{amend: true, head: c.status.Head.OID, text: "better subject\n\nbody"}
	drainCommit(t, c, c.prepareCommitPrompt(true))
	assert.Contains(t, c.View(), "better subject")
	press(t, c, "esc")
	c.status.Head.OID = "another"
	drainCommit(t, c, c.prepareCommitPrompt(true))
	assert.NotContains(t, c.View(), "better subject")
}

func TestCommitModel_ScopedUnstageAllOfARename(t *testing.T) {
	dir := e2eRepo(t)
	gitOutput(t, dir, "stash", "-q")
	gitOutput(t, dir, "mv", "a.txt", "ren.txt")
	c := newGitCommit(t, dir)
	c.filter = func(string) bool { return true }
	press(t, c, "u")
	assert.Empty(t, gitOutput(t, dir, "diff", "--cached", "--name-only"))
}

func TestCommitModel_UnstagingARenameDuringAMerge(t *testing.T) {
	st := mergingStatus()
	st.Files = append(st.Files, gitops.StatusEntry{Path: "new.go", OrigPath: "old.go", Index: 'R', Worktree: gitops.Unmodified})
	repo := newRepoMock(st)
	c := newTestCommit(t, repo)
	loadAll(t, c)
	require.True(t, c.list.SelectByKey("s:new.go"))
	press(t, c, " ")
	require.Len(t, repo.UnstageDuringMergeCalls(), 1)
	assert.Equal(t, "old.go", repo.UnstageDuringMergeCalls()[0].F.OrigPath, "gitops resets both halves of the rename")
}

func TestCommitModel_CursorStaysInTheSection(t *testing.T) {
	staged := map[string]bool{}
	repo := newRepoMock(gitops.Status{})
	repo.StatusFunc = func(context.Context) (gitops.Status, error) {
		st := worktreeFiles("a", "b", "c")
		for i := range st.Files {
			if staged[st.Files[i].Path] {
				st.Files[i].Index, st.Files[i].Worktree = 'M', gitops.Unmodified
			}
		}

		return st, nil
	}
	var order []string
	repo.StageFilesFunc = func(_ context.Context, p []string) error {
		staged[p[0]] = true
		order = append(order, p[0])

		return nil
	}
	c := newTestCommit(t, repo)
	loadAll(t, c)
	for range 3 {
		press(t, c, " ")
	}

	assert.Equal(t, []string{"a", "b", "c"}, order)
	assert.Empty(t, repo.UnstageFilesCalls())
}

func TestCommitModel_NextFileDoesNotInheritTheRow(t *testing.T) {
	const raw = "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1,12 +1,12 @@\n-x1\n+y1\n 2\n 3\n 4\n 5\n 6\n 7\n 8\n 9\n 10\n-x11\n+y11\n 12\n"
	repo := newRepoMock(worktreeFiles("a", "b"))
	repo.StagingDiffFunc = func(context.Context, gitops.DiffSpec) (string, error) { return raw, nil }
	repo.ApplyLinesFunc = func(context.Context, gitops.LineRequest) error {
		repo.StatusFunc = func(context.Context) (gitops.Status, error) { return worktreeFiles("b"), nil }

		return nil
	}
	c := newTestCommit(t, repo)
	loadAll(t, c)
	first := c.diff.paneCursor()
	press(t, c, "enter")
	c.diff.setPaneCursor(12)
	press(t, c, "s")
	assert.Equal(t, "b", c.staging.spec.Path)
	assert.Equal(t, first, c.diff.paneCursor())
	assert.Equal(t, focusDiff, c.focus)
}

func TestCommitModel_RefusedLineOperationKeepsTheSelection(t *testing.T) {
	c := newSelectCommit(t)
	c.diff.setPaneCursor(2) // a changed line
	press(t, c, "v")
	mode := c.staging.mode
	require.NotEqual(t, selectLine, mode)
	c.busy = "fetch"
	press(t, c, " ")
	assert.Contains(t, c.hint, "fetch in progress")
	assert.Equal(t, mode, c.staging.mode)
	assert.Equal(t, -1, c.staging.restoreRow)
}

func TestPatchSection_Paths(t *testing.T) {
	tests := []struct{ name, raw, path, display string }{
		{"binary with spaces", "diff --git a/my pic.png b/my pic.png\nindex 1..2 100644\nBinary files a/my pic.png and b/my pic.png differ\n", "my pic.png", "my pic.png"},
		{"text with spaces", "diff --git a/my f.go b/my f.go\n--- a/my f.go\t\n+++ b/my f.go\t\n@@ -1 +1 @@\n-a\n+b\n", "my f.go", "my f.go"},
		{"quoted", "diff --git \"a/\\321\\204.txt\" \"b/\\321\\204.txt\"\n--- \"a/\\321\\204.txt\"\n+++ \"b/\\321\\204.txt\"\n@@ -1 +1 @@\n-a\n+b\n", "ф.txt", "ф.txt"},
		{"quoted binary", "diff --git \"a/\\321\\204.png\" \"b/\\321\\204.png\"\nBinary files differ\n", "ф.png", "ф.png"},
		{"pure rename", "diff --git a/old name b/new name\nsimilarity index 100%\nrename from old name\nrename to new name\n", "new name", "old name -> new name"},
		{"deleted binary", "diff --git a/x.png b/x.png\ndeleted file mode 100644\nBinary files a/x.png and /dev/null differ\n", "x.png", "x.png (deleted)"},
		{"control characters", "diff --git \"a/x\\033[31m\" \"b/x\\033[31m\"\nnew file mode 100644\n", "x\x1b[31m", "x[31m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := splitPatchFiles(tt.raw)
			require.Len(t, files, 1)
			assert.Equal(t, tt.path, files[0].path)
			assert.Equal(t, tt.display, files[0].display)
		})
	}
}

func TestCommitModel_ClickBelowTheListSelectsNothing(t *testing.T) {
	paths := make([]string, 60)
	for i := range paths {
		paths[i] = strings.Repeat("x", i+1)
	}

	c := newTestCommit(t, newRepoMock(worktreeFiles(paths...)))
	loadAll(t, c)
	c.View()
	before := c.list.CursorIndex()
	for _, y := range []int{38, 39} { // bottom border and status bar
		c.Update(click(3, y))
		assert.Equal(t, before, c.list.CursorIndex(), "row %d", y)
	}

	c.Update(click(3, 37))
	assert.NotEqual(t, before, c.list.CursorIndex(), "the last visible row is still clickable")
}

func TestCommitModel_TabSwitchShowsTheSidePane(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	press(t, c, "t")
	require.True(t, c.sideHidden)
	press(t, c, "2")
	assert.False(t, c.sideHidden)
	assert.Equal(t, focusSide, c.focus)
}

func TestCommitModel_EmptyTreeKeepsFocusOffAHiddenPane(t *testing.T) {
	repo := newRepoMock(sampleStatus())
	c := newTestCommit(t, repo)
	loadAll(t, c)
	press(t, c, "t")
	repo.StatusFunc = func(context.Context) (gitops.Status, error) { return gitops.Status{}, nil }
	drainCommit(t, c, c.Refresh())
	assert.Equal(t, focusDiff, c.focus)
}

func TestCommitModel_LogRefreshKeepsTheDiffCursor(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	press(t, c, "3")
	press(t, c, "l")
	c.diff.setPaneCursor(5)
	press(t, c, "R")
	assert.Equal(t, 5, c.diff.paneCursor())

	press(t, c, "h")
	press(t, c, "esc")
	c.focus = focusSide
	press(t, c, "j")
	assert.NotEqual(t, 5, c.diff.paneCursor(), "another commit starts at its top")
}

func TestCommitModel_FailedHistoryDiffClearsThePane(t *testing.T) {
	repo := newRepoMock(sampleStatus())
	c := newTestCommit(t, repo)
	loadAll(t, c)
	press(t, c, "3")
	require.NotZero(t, c.diff.paneRowCount())
	repo.RangeDiffFunc = func(context.Context, string, int) (string, error) { return "", errors.New("bad object") }
	press(t, c, "j")
	assert.Zero(t, c.diff.paneRowCount())
	assert.Contains(t, c.hint, "bad object")
	assert.NotEmpty(t, c.hist.note)
}

// nameRecorder records the file names rows are highlighted under.
type nameRecorder struct {
	SyntaxHighlighter

	names []string
}

func (r *nameRecorder) HighlightLines(name string, lines []git.DiffLine) []string {
	r.names = append(r.names, name)

	return r.SyntaxHighlighter.HighlightLines(name, lines)
}

func TestCommitModel_ThemeChangeRepaintsListsAndEntryDiff(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	press(t, c, "3")
	rec := &nameRecorder{SyntaxHighlighter: noopHighlighter()}
	files := splitPatchFiles(multiFilePatch)
	res := style.NewResolver(style.Colors{AddFg: "#010203"})
	c.setStyle(c.styleGen+1, res, style.NewRenderer(res), style.SGR{}, rec)

	require.GreaterOrEqual(t, len(rec.names), len(files))
	want := make([]string, 0, len(files))
	for _, f := range files {
		want = append(want, f.path)
	}

	assert.Equal(t, want, rec.names[len(rec.names)-len(files):], "every section is highlighted by its own name, last")
	i := slices.IndexFunc(c.list.Rows(), func(r sidepane.ListRow) bool { return r.Key == "s:staged.go" })
	require.GreaterOrEqual(t, i, 0)
	assert.Contains(t, c.list.Rows()[i].Prefix, "38;2;1;2;3")
}

func TestCommitModel_HookBackgroundChildDoesNotBlock(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	c.run = func(cmd *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		return func() tea.Msg { return done(cmd.Run()) }
	}
	start := time.Now()
	cmd := c.runInteractive(interactive{name: opCommit, cmd: exec.Command("sh", "-c", "sleep 4 & exit 0"), capture: captureStderr})
	require.NotNil(t, cmd)
	msg, ok := cmd().(commitProcessDoneMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	assert.Less(t, time.Since(start), 3*time.Second)
}

func TestApp_PlanRunsOnACopyAndHoldsTheOperation(t *testing.T) {
	planner := &markingPlanner{}
	app := planApp(t, planner)
	plan := app.review.stage.plan
	plan.ToggleFile("x")
	planner.during = func(got *stageplan.Plan) {
		plan.ToggleFile("y")
		assert.NotSame(t, plan, got)
		assert.False(t, got.Has("y"))
	}

	next, cmd := app.applyPlan(plan)
	require.NotNil(t, cmd)
	assert.NotEmpty(t, app.commit.busy, "other writes wait for the run")
	_, second := app.applyPlan(plan)
	assert.Nil(t, second)

	planner.err = errors.New("nope")
	updated, _ := updateApp(t, next.(App), cmd())
	assert.Empty(t, updated.commit.busy, "a failed run ends too")

	app.commit.busy = "stage all"
	refused, cmd := app.applyPlan(plan)
	assert.Nil(t, cmd)
	assert.Contains(t, refused.(App).review.keys.hint, "stage all in progress")
}

// markingPlanner runs a callback while the plan is being applied.
type markingPlanner struct {
	during func(*stageplan.Plan)
	err    error
}

func (p *markingPlanner) ApplyPlan(_ context.Context, plan *stageplan.Plan) (stageplan.Result, error) {
	p.during(plan)

	return stageplan.Result{}, p.err
}

func TestApp_QuitFromCommitModeAsksAboutPendingMarks(t *testing.T) {
	app := planApp(t, &plannerStub{})
	app.review.stage.plan.ToggleFile("x")
	app, _ = updateApp(t, app, altG())
	require.Equal(t, ModeCommit, app.Mode())

	app, _ = updateApp(t, app, keyRunes("q"))
	assert.Equal(t, ModeReview, app.Mode(), "the question is asked where the marks are")
	assert.True(t, app.review.stage.confirmQuit)
	_, cmd := updateApp(t, app, keyRunes("y"))
	require.NotNil(t, cmd)
	assert.Equal(t, tea.Quit(), cmd())
}

func TestCommitModel_StatusBarStaysOnOneRow(t *testing.T) {
	c := newTestCommit(t, newRepoMock(worktreeFiles("a")))
	loadAll(t, c)

	for _, width := range []int{40, 60, 80, 91, 120} {
		c.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		c.hint = ""
		assert.Equal(t, 30, lipgloss.Height(c.View()), "idle bar at %d columns", width)

		c.hint = strings.Repeat("long hint ", 30)
		assert.Equal(t, 30, lipgloss.Height(c.View()), "long hint at %d columns", width)
	}
}
