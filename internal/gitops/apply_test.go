package gitops

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/patch"
	"github.com/yousysadmin/igit/internal/stageplan"
)

// applyTo applies op to the lines of path whose text with its sign is in want.
func applyTo(t *testing.T, g *Git, spec DiffSpec, op LineOp, want ...string) error {
	t.Helper()
	raw, err := g.StagingDiff(t.Context(), spec)
	require.NoError(t, err)
	var indices []int
	for i, line := range strings.Split(raw, "\n") {
		if slices.Contains(want, line) {
			indices = append(indices, i)
		}
	}

	require.Len(t, indices, len(want), raw)

	return g.ApplyLines(t.Context(), LineRequest{Raw: raw, Path: spec.Path, Indices: indices, Op: op})
}

func TestApplyLines_noFinalNewline(t *testing.T) {
	tests := []struct {
		name            string
		before, after   string
		op              LineOp
		lines           []string
		wantIndex, want string
	}{
		{name: "stage an added last line only", before: "a", after: "a\nb", op: StageLines, lines: []string{"+b"}, wantIndex: "a\nb", want: "a\nb"},
		{name: "stage the newline itself", before: "a", after: "a\nb\n", op: StageLines, lines: []string{"-a", "+a"}, wantIndex: "a\n", want: "a\nb\n"},
		{name: "discard the added last line", before: "a", after: "a\nb", op: DiscardLines, lines: []string{"+b"}, wantIndex: "a", want: "a\n"},
		{name: "stage a deletion in front", before: "x\na", after: "a", op: StageLines, lines: []string{"-x"}, wantIndex: "a", want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := setupRepo(t)
			writeRepoFile(t, g.WorkDir(), "f", tt.before)
			gitRun(t, g.WorkDir(), "add", "f")
			writeRepoFile(t, g.WorkDir(), "f", tt.after)

			require.NoError(t, applyTo(t, g, DiffSpec{Path: "f"}, tt.op, tt.lines...))
			assert.Equal(t, tt.wantIndex, gitOut(t, g.WorkDir(), "show", ":f"))
			assert.Equal(t, tt.want, readFile(t, g, "f"))
		})
	}
}

func TestApplyLines_keepsModeAndName(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "run.sh", "a\nb\n")
	require.NoError(t, os.Chmod(filepath.Join(dir, "run.sh"), 0o755)) //nolint:gosec // an executable file is the point of the test
	require.NoError(t, os.Symlink("a.txt", filepath.Join(dir, "link")))
	writeRepoFile(t, dir, "tab\tname", "q\n")

	require.NoError(t, applyTo(t, g, DiffSpec{Path: "run.sh", Untracked: true}, StageLines, "+a"))
	require.NoError(t, applyTo(t, g, DiffSpec{Path: "link", Untracked: true}, StageLines, "+a.txt"))
	require.NoError(t, applyTo(t, g, DiffSpec{Path: "tab\tname", Untracked: true}, StageLines, "+q"))

	assert.True(t, strings.HasPrefix(gitOut(t, dir, "ls-files", "-s", "run.sh"), "100755 "))
	assert.True(t, strings.HasPrefix(gitOut(t, dir, "ls-files", "-s", "link"), "120000 "))
	assert.Equal(t, "q\n", gitOut(t, dir, "show", ":tab\tname"))
}

func TestApplyLines_deletedFile(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	require.NoError(t, os.Remove(filepath.Join(dir, "a.txt")))

	// a part of the lines leaves a shorter file in the index
	require.NoError(t, applyTo(t, g, DiffSpec{Path: "a.txt"}, StageLines, "-two"))
	assert.Equal(t, "one\nthree\n", gitOut(t, dir, "show", ":a.txt"))

	// the rest of them is the deletion
	require.NoError(t, applyTo(t, g, DiffSpec{Path: "a.txt"}, StageLines, "-one", "-three"))
	assert.Equal(t, "D ", statusMap(t, g)["a.txt"].ShortStatus())
}

func TestApplyLines_typeChange(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	require.NoError(t, os.Remove(filepath.Join(dir, "a.txt")))
	require.NoError(t, os.Symlink("target", filepath.Join(dir, "a.txt")))

	require.ErrorIs(t, applyTo(t, g, DiffSpec{Path: "a.txt"}, StageLines, "+target"), ErrTypeChange)
	assert.Empty(t, gitOut(t, dir, "diff", "--cached", "--name-only"))
}

func TestStagingDiff_userConfigDoesNotChangeTheFormat(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "f", "a\n\nb\nc\n")
	gitRun(t, dir, "add", "f")
	for _, name := range []string{"diff.suppressBlankEmpty", "diff.noprefix"} {
		gitRun(t, dir, "config", name, "true")
	}

	writeRepoFile(t, dir, "f", "a\n\nB\nc\n")

	require.NoError(t, applyTo(t, g, DiffSpec{Path: "f"}, StageLines, "-b", "+B"))
	assert.Equal(t, "a\n\nB\nc\n", gitOut(t, dir, "show", ":f"))

	// a new file is applied with the header git wrote
	writeRepoFile(t, dir, "sub/new", "x\n")
	require.NoError(t, applyTo(t, g, DiffSpec{Path: "sub/new", Untracked: true}, StageLines, "+x"))
	assert.Equal(t, "x\n", gitOut(t, dir, "show", ":sub/new"))
}

func TestApplyPlan_rename(t *testing.T) {
	body := "one\ntwo\nthree\nfour\nfive\nsix\n"
	setup := func(t *testing.T) (*Git, []git.DiffLine) {
		t.Helper()
		g := setupRepo(t)
		dir := g.WorkDir()
		writeRepoFile(t, dir, "old", body)
		gitRun(t, dir, "add", "old")
		gitRun(t, dir, "commit", "-q", "-m", "old")
		require.NoError(t, os.Remove(filepath.Join(dir, "old")))
		writeRepoFile(t, dir, "new", body+"added\nmore\n")
		lines, err := git.NewGit(dir).FileDiff(git.FileDiffRequest{Path: "new", OldPath: "old"})
		require.NoError(t, err)

		return g, lines
	}

	t.Run("whole file stages both halves", func(t *testing.T) {
		g, _ := setup(t)
		plan := stageplan.New()
		plan.ToggleFile("new")
		plan.SetOldPath("new", "old")
		_, err := g.ApplyPlan(t.Context(), plan)
		require.NoError(t, err)
		assert.Equal(t, "R  old -> new\n", gitOut(t, g.WorkDir(), "status", "--short"))
	})

	t.Run("one line of it", func(t *testing.T) {
		g, lines := setup(t)
		at := slices.IndexFunc(lines, func(l git.DiffLine) bool { return l.Content == "added" })
		require.GreaterOrEqual(t, at, 0)
		plan := stageplan.New()
		plan.ToggleRange("new", stageplan.NewRange(lines[at:at+1]))
		plan.SetOldPath("new", "old")
		res, err := g.ApplyPlan(t.Context(), plan)
		require.NoError(t, err)
		require.Equal(t, []string{"new"}, res.Staged)
		assert.Equal(t, body+"added\n", gitOut(t, g.WorkDir(), "show", ":new"))
		assert.Empty(t, gitOut(t, g.WorkDir(), "ls-files", "old"))
	})

	t.Run("an origin that is back stays", func(t *testing.T) {
		g, _ := setup(t)
		writeRepoFile(t, g.WorkDir(), "old", body)
		plan := stageplan.New()
		plan.ToggleFile("new")
		plan.SetOldPath("new", "old")
		_, err := g.ApplyPlan(t.Context(), plan)
		require.NoError(t, err)
		assert.Equal(t, "old\n", gitOut(t, g.WorkDir(), "ls-files", "old"))
	})
}

func TestApplyPlan_crlf(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "f", "a\r\nb\r\n")
	gitRun(t, dir, "add", "f")
	writeRepoFile(t, dir, "f", "a\r\nB\r\n")
	lines, err := git.NewGit(dir).FileDiff(git.FileDiffRequest{Path: "f"})
	require.NoError(t, err)

	plan := stageplan.New()
	plan.ToggleRange("f", stageplan.NewRange(lines))
	res, err := g.ApplyPlan(t.Context(), plan)
	require.NoError(t, err)
	assert.Equal(t, []string{"f"}, res.Staged)
	assert.Equal(t, "a\r\nB\r\n", gitOut(t, dir, "show", ":f"))
}

// TestApplyLines_randomSelections stages and discards random subsets of random
// edits, with and without a newline at the end of either side, and compares the
// lines that come out with the ones the selection asks for.
func TestApplyLines_randomSelections(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // repeatable test data
	text := func(lines []string) string {
		body := strings.Join(lines, "\n")
		if len(lines) > 0 && rnd.IntN(2) == 0 {
			body += "\n"
		}

		return body
	}
	for range 60 {
		count := rnd.IntN(12)
		before, after := make([]string, 0, count), make([]string, 0, 2*count)
		for n := range count {
			line := fmt.Sprintf("o%d", n)
			before = append(before, line)
			switch rnd.IntN(5) {
			case 0:
			case 1:
				after = append(after, "n"+line)
			case 2:
				after = append(after, line, "i"+line)
			default:
				after = append(after, line)
			}
		}

		writeRepoFile(t, dir, "f", text(before))
		gitRun(t, dir, "add", "f")
		writeRepoFile(t, dir, "f", text(after))

		raw, err := g.StagingDiff(t.Context(), DiffSpec{Path: "f"})
		require.NoError(t, err)
		p, err := patch.Parse(raw)
		require.NoError(t, err)
		op, want := StageLines, slices.Clone(before)
		if rnd.IntN(2) == 0 {
			op, want = DiscardLines, slices.Clone(after)
		}

		var indices []int
		for i, line := range p.Lines() {
			if !line.IsChange() || rnd.IntN(2) == 0 {
				continue
			}

			indices = append(indices, i)
			if (line.Kind == patch.KindAddition) == (op == StageLines) {
				want = append(want, line.Content[1:])
				continue
			}

			at := slices.Index(want, line.Content[1:])
			want = slices.Delete(want, at, at+1)
		}

		if len(indices) == 0 {
			continue
		}

		require.NoError(t, g.ApplyLines(t.Context(), LineRequest{Raw: raw, Path: "f", Indices: indices, Op: op}), raw)
		got := gitOut(t, dir, "show", ":f")
		if op == DiscardLines {
			got = readFile(t, g, "f")
		}

		assert.ElementsMatch(t, want, strings.Fields(got), "op %v, selected %v of\n%s", op, indices, raw)
	}
}

func TestApplyLines_discardingAnUntrackedFile(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "new", "x\ny\n")
	spec := DiffSpec{Path: "new", Untracked: true}

	require.NoError(t, applyTo(t, g, spec, DiscardLines, "+x"))
	assert.Equal(t, "y\n", readFile(t, g, "new"))
	require.NoError(t, applyTo(t, g, spec, DiscardLines, "+y"))
	assert.NoFileExists(t, filepath.Join(dir, "new"))
}
