package forge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
)

// testRepo is a real repository. Commands other than git go to the fake.
type testRepo struct {
	t    *testing.T
	dir  string
	fake *fakeRunner
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	r := &testRepo{t: t, dir: t.TempDir(), fake: &fakeRunner{}}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.name", "t")
	r.git("config", "user.email", "t@example.com")

	return r
}

func (r *testRepo) run(ctx context.Context, dir, name, stdin string, args ...string) (string, error) {
	if name != "git" {
		return r.fake.run(ctx, dir, name, stdin, args...)
	}

	return execRunner(ctx, dir, name, stdin, args...)
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	out, err := execRunner(r.t.Context(), r.dir, "git", "", args...)
	require.NoError(r.t, err)

	return strings.TrimSpace(out)
}

func (r *testRepo) write(path string, lines ...string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	require.NoError(r.t, os.MkdirAll(filepath.Dir(full), 0o700))
	require.NoError(r.t, os.WriteFile(full, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
}

func (r *testRepo) commit() string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c")

	return r.git("rev-parse", "HEAD")
}

// numbered returns "line 1" to "line n".
func numbered(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}

	return lines
}

func TestAnchor_incrementalRemovalUsesMergeBaseNumbers(t *testing.T) {
	r := newTestRepo(t)
	base := numbered(30)
	r.write("a.go", base...)
	mergeBase := r.commit()

	// the reviewed state has three lines on top, one of them the author's own
	// that goes away again
	reviewed := append([]string{"top 1", "top 2", "top 3"}, base...)
	r.write("a.go", reviewed...)
	reviewBase := r.commit()

	// since then "line 20" (23 in the reviewed file) and "top 2" are removed
	head := append([]string{"top 1", "top 3"}, base[:19]...)
	r.write("a.go", append(head, base[20:]...)...)
	headSHA := r.commit()

	pr := PullRequest{MergeBase: mergeBase, HeadSHA: headSHA, ReviewBase: reviewBase}
	annots := []annot.Annotation{
		{File: "a.go", Line: 23, Type: "-", Comment: "why"},
		{File: "a.go", Line: 2, Type: "-", Comment: "never in the request"},
	}

	plan, _, err := anchor(t.Context(), r.run, r.dir, pr, annots)
	require.NoError(t, err)
	assert.Equal(t, []Comment{{Path: "a.go", Body: "why", Line: 20, Side: "LEFT"}}, plan.Comments)
	assert.Equal(t, annots[1:], plan.Outside, "a line the merge base never had goes into the body as written")
}

func TestAnchor_renamedFile(t *testing.T) {
	r := newTestRepo(t)
	base := numbered(30)
	r.write("old.go", base...)
	mergeBase := r.commit()

	r.git("mv", "old.go", "new.go")
	changed := append([]string{}, base...)
	changed[14] = "changed"
	r.write("new.go", changed...)
	headSHA := r.commit()

	pr := PullRequest{MergeBase: mergeBase, HeadSHA: headSHA}
	annots := []annot.Annotation{
		{File: "new.go", Line: 15, Type: "-", Comment: "removed"},
		{File: "new.go", Line: 15, Type: "+", Comment: "added"},
		{File: "new.go", Line: 1, Type: " ", Comment: "not in the diff"},
	}

	plan, diffs, err := anchor(t.Context(), r.run, r.dir, pr, annots)
	require.NoError(t, err)
	assert.Equal(t, []Comment{
		{Path: "new.go", Body: "removed", Line: 15, Side: "LEFT"},
		{Path: "new.go", Body: "added", Line: 15, Side: "RIGHT"},
	}, plan.Comments)
	assert.Equal(t, annots[2:], plan.Outside)

	note := noteFor(pr, plan.Comments[0], diffs["new.go"])
	assert.Equal(t, "old.go", note.Position.OldPath)
	assert.Equal(t, "new.go", note.Position.NewPath)
}

func TestAnchor_pureRename(t *testing.T) {
	r := newTestRepo(t)
	r.write("old.go", numbered(10)...)
	mergeBase := r.commit()
	r.git("mv", "old.go", "new.go")
	headSHA := r.commit()

	annots := []annot.Annotation{{File: "new.go", Line: 3, Type: " ", Comment: "x"}}
	plan, _, err := anchor(t.Context(), r.run, r.dir, PullRequest{MergeBase: mergeBase, HeadSHA: headSHA}, annots)
	require.NoError(t, err)
	assert.Equal(t, annots, plan.Outside, "nothing of the file is in the diff")
}

func TestAnchor_hunksAreTheServices(t *testing.T) {
	r := newTestRepo(t)
	// a user setting that shows two hunks as one
	r.git("config", "diff.interHunkContext", "50")
	base := numbered(40)
	r.write("a.go", base...)
	mergeBase := r.commit()

	changed := append([]string{}, base...)
	changed[4], changed[24] = "five", "twenty five"
	r.write("a.go", changed...)
	headSHA := r.commit()

	annots := []annot.Annotation{
		{File: "a.go", Line: 15, Type: " ", Comment: "between the hunks"},
		{File: "a.go", Line: 5, EndLine: 25, Type: "+", Comment: "spans two"},
		{File: "a.go", Line: 5, EndLine: 7, Type: "+", Comment: "inside one"},
	}
	plan, _, err := anchor(t.Context(), r.run, r.dir, PullRequest{MergeBase: mergeBase, HeadSHA: headSHA}, annots)
	require.NoError(t, err)
	assert.Equal(t, annots[:1], plan.Outside)
	assert.Equal(t, []Comment{
		{Path: "a.go", Body: "spans two", Line: 5, Side: "RIGHT"},
		{Path: "a.go", Body: "inside one", Line: 7, Side: "RIGHT", StartLine: 5, StartSide: "RIGHT"},
	}, plan.Comments)
}

func TestAnchor_literalPaths(t *testing.T) {
	r := newTestRepo(t)
	r.write("keep", "x")
	mergeBase := r.commit()
	r.write(":(top)x", "one", "two")
	r.write("a*.go", "one")
	headSHA := r.commit()

	annots := []annot.Annotation{
		{File: ":(top)x", Line: 2, Type: "+", Comment: "a"},
		{File: "a*.go", Line: 1, Type: "+", Comment: "b"},
	}
	plan, _, err := anchor(t.Context(), r.run, r.dir, PullRequest{MergeBase: mergeBase, HeadSHA: headSHA}, annots)
	require.NoError(t, err)
	assert.Len(t, plan.Comments, 2)
}

func TestReanchor_followsRename(t *testing.T) {
	r := newTestRepo(t)
	base := numbered(20)
	r.write("old.go", base...)
	reviewed := r.commit()
	r.git("mv", "old.go", "new.go")
	r.write("new.go", append([]string{"top"}, base...)...)
	headSHA := r.commit()

	got := reanchor(t.Context(), r.run, r.dir, PullRequest{HeadSHA: headSHA}, []LineComment{
		{Path: "old.go", Side: "RIGHT", Outdated: true, OrigLine: 7, OrigSHA: reviewed},
	})
	assert.Equal(t, []LineComment{
		{Path: "new.go", Line: 8, Side: "RIGHT", Outdated: true, OrigPath: "old.go", OrigLine: 7, OrigSHA: reviewed},
	}, got)
}

func TestGitLab_Comments_outdatedAndFileNotes(t *testing.T) {
	r := newTestRepo(t)
	base := numbered(10)
	r.write("a.go", base...)
	reviewed := r.commit()
	r.write("a.go", append([]string{"top"}, base...)...)
	headSHA := r.commit()

	r.fake.answers = map[string]string{"glab api --paginate": `[{"notes":[
		{"type":"DiffNote","body":"moved","author":{"username":"ann"},"position":{"head_sha":"` + reviewed + `","position_type":"text","new_path":"a.go","old_path":"a.go","new_line":4}},
		{"type":"DiffNote","body":"current","author":{"username":"ann"},"position":{"head_sha":"` + headSHA + `","position_type":"text","new_path":"a.go","old_path":"a.go","new_line":4}},
		{"type":"DiffNote","body":"file","author":{"username":"ann"},"position":{"head_sha":"` + headSHA + `","position_type":"file","new_path":"a.go","old_path":"a.go"}}]}]`}

	pr := resolvedMR()
	pr.HeadSHA = headSHA
	got, err := NewGitLabWithRunner(r.dir, r.run).Comments(t.Context(), pr)
	require.NoError(t, err)
	assert.Equal(t, []LineComment{
		{Path: "a.go", Line: 5, Side: "RIGHT", Author: "ann", Body: "moved", Outdated: true, OrigLine: 4, OrigSHA: reviewed},
		{Path: "a.go", Line: 4, Side: "RIGHT", Author: "ann", Body: "current"},
		{Path: "a.go", Side: "RIGHT", Author: "ann", Body: "file"},
	}, got)
}
