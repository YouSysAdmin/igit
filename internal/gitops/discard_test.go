package gitops

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mergeWith commits ours on main and theirs on a side branch, each edit applied
// to the same base, and merges the two into a conflict.
func mergeWith(t *testing.T, g *Git, ours, theirs func()) {
	t.Helper()
	dir := g.WorkDir()
	commitAll := func(msg string) {
		gitRun(t, dir, "add", "-A")
		gitRun(t, dir, "commit", "-q", "-m", msg)
	}
	gitRun(t, dir, "checkout", "-q", "-b", "side")
	theirs()
	commitAll("theirs")
	gitRun(t, dir, "checkout", "-q", "main")
	ours()
	commitAll("ours")
	require.Error(t, g.Merge(t.Context(), "side", MergeOpts{}))
}

func TestDiscard_conflicts(t *testing.T) {
	tests := []struct {
		name, xy     string
		path         string
		ours, theirs string // content of path on each side, empty for no file
		want         string // content after the discard, empty for no file
	}{
		{name: "changed on both sides", xy: "UU", path: "a.txt", ours: "ours\n", theirs: "theirs\n", want: "ours\n"},
		{name: "added on both sides", xy: "AA", path: "new.txt", ours: "ours\n", theirs: "theirs\n", want: "ours\n"},
		{name: "deleted by us", xy: "DU", path: "a.txt", theirs: "theirs\n"},
		{name: "deleted by them", xy: "UD", path: "a.txt", ours: "ours\n", want: "ours\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := setupRepo(t)
			dir := g.WorkDir()
			write := func(content string) func() {
				return func() {
					if content == "" {
						require.NoError(t, os.Remove(filepath.Join(dir, tt.path)))

						return
					}

					writeRepoFile(t, dir, tt.path, content)
				}
			}
			mergeWith(t, g, write(tt.ours), write(tt.theirs))
			f := statusMap(t, g)[tt.path]
			require.Equal(t, tt.xy, f.ConflictXY)

			require.NoError(t, g.Discard(t.Context(), f, DiscardAll, false))
			assert.NotContains(t, statusMap(t, g), tt.path)
			if tt.want == "" {
				assert.NoFileExists(t, filepath.Join(dir, tt.path))

				return
			}

			assert.Equal(t, tt.want, readFile(t, g, tt.path))
		})
	}
}

func TestResolveConflict_sideThatDeletedTheFile(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	mergeWith(t, g,
		func() { writeRepoFile(t, dir, "a.txt", "ours\n") },
		func() { require.NoError(t, os.Remove(filepath.Join(dir, "a.txt"))) })

	require.NoError(t, g.ResolveConflict(t.Context(), "a.txt", false))
	assert.NoFileExists(t, filepath.Join(dir, "a.txt"))
	assert.Equal(t, "D ", statusMap(t, g)["a.txt"].ShortStatus(), "the deletion is staged as the resolution")
}

func TestDiscard_copyLeavesItsSourceAlone(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	gitRun(t, dir, "config", "status.renames", "copies")
	writeRepoFile(t, dir, "copy.txt", "one\ntwo\nthree\n")
	writeRepoFile(t, dir, "a.txt", "one\ntwo\nthree\nstaged\n")
	gitRun(t, dir, "add", "-A")
	writeRepoFile(t, dir, "a.txt", "one\ntwo\nthree\nstaged\nunstaged\n")
	f := statusMap(t, g)["copy.txt"]
	require.Equal(t, ChangeCode('C'), f.Index)
	require.Equal(t, "a.txt", f.OrigPath)

	require.NoError(t, g.Discard(t.Context(), f, DiscardAll, false))
	assert.NoFileExists(t, filepath.Join(dir, "copy.txt"))
	assert.Equal(t, "one\ntwo\nthree\nstaged\nunstaged\n", readFile(t, g, "a.txt"))
	assert.Equal(t, "MM", statusMap(t, g)["a.txt"].ShortStatus())
}

func TestDiscard_intentToAdd(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "new.txt", "new\n")
	gitRun(t, dir, "add", "-N", "new.txt")

	require.NoError(t, g.Discard(t.Context(), statusMap(t, g)["new.txt"], DiscardUnstaged, false))
	assert.NoFileExists(t, filepath.Join(dir, "new.txt"), "checking out the empty index entry would leave an empty file")
	assert.Empty(t, statusMap(t, g))
}

func TestDiscard_refusesNestedRepository(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "nested/work.txt", "precious\n")
	gitRun(t, filepath.Join(dir, "nested"), "init", "-q")
	f := statusMap(t, g)["nested/"]
	require.True(t, f.Untracked)

	require.ErrorIs(t, g.Discard(t.Context(), f, DiscardUnstaged, false), ErrNestedRepo)
	assert.Equal(t, "precious\n", readFile(t, g, "nested/work.txt"))
}

func TestUnstageDuringMerge_keepsWorktreeEdits(t *testing.T) {
	g := setupConflict(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "a.txt", "staged\n")
	gitRun(t, dir, "add", "a.txt")
	writeRepoFile(t, dir, "a.txt", "staged\nnot staged\n")

	require.NoError(t, g.UnstageDuringMerge(t.Context(), statusMap(t, g)["a.txt"], false))
	assert.Equal(t, "staged\nnot staged\n", readFile(t, g, "a.txt"))
}

func TestUnstageDuringMerge_rename(t *testing.T) {
	g := setupConflict(t)
	gitRun(t, g.WorkDir(), "mv", "a.txt", "renamed.txt")

	require.NoError(t, g.UnstageDuringMerge(t.Context(), statusMap(t, g)["renamed.txt"], false))
	st, err := g.Status(t.Context())
	require.NoError(t, err)
	assert.Empty(t, st.Staged(), "both halves of the rename leave the index")
}
