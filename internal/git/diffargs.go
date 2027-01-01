package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/yousysadmin/igit/internal/patch"
)

// DiffArgs returns the arguments every parsed `git diff` starts with, followed
// by extra. They pin what a user's configuration could change about the output:
// color, external diff drivers, blank context lines, quoted paths and the a/
// and b/ path prefixes.
func DiffArgs(extra ...string) []string {
	args := []string{
		"-c", "diff.suppressBlankEmpty=false", "-c", "core.quotepath=false",
		"diff", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/",
	}

	return append(args, extra...)
}

// WorktreeDiff runs a worktree diff of path, args holding the complete command.
// An unmerged path has no plain worktree diff: git answers with a combined diff
// no unified parser can read, so callers pass --ours, which compares against
// our side and shows the conflict markers. A modify/delete conflict has nothing
// on our side either and git only announces the path. The decision there is
// whether to keep the file at all, so the whole file is shown instead.
func (r *Runner) WorktreeDiff(ctx context.Context, path string, args []string) (string, error) {
	out, err := r.Run(ctx, RunOpts{Background: true}, args...)
	if err != nil || !strings.HasPrefix(out, "* Unmerged path") || strings.Contains(out, "\n@@") {
		return out, err
	}

	if _, statErr := os.Stat(filepath.Join(r.workDir, path)); statErr != nil {
		return "", nil //nolint:nilerr // a path gone from the worktree has no content to show
	}

	return r.NewFileDiff(ctx, path)
}

// NewFileDiff renders a file of the working tree as one addition. extra goes in
// front of the paths.
func (r *Runner) NewFileDiff(ctx context.Context, path string, extra ...string) (string, error) {
	args := append(DiffArgs("--no-textconv", "--no-index"), extra...)

	// --no-index implies --exit-code, so a non-empty diff exits 1
	return r.Run(ctx, RunOpts{Background: true, OkExitCodes: []int{1}}, append(args, "--", os.DevNull, path)...)
}

// DiffLineFromPatch converts a line of a parsed patch to a display row. A hunk
// header becomes a divider. ok is false for the lines no view shows, file
// headers and no-newline markers.
func DiffLineFromPatch(v patch.ViewLine) (line DiffLine, ok bool) {
	line = DiffLine{OldNum: v.OldNum, NewNum: v.NewNum, Content: v.Content}
	switch v.Kind {
	case patch.KindAddition:
		line.ChangeType = ChangeAdd
	case patch.KindDeletion:
		line.ChangeType = ChangeRemove
	case patch.KindContext:
		line.ChangeType = ChangeContext
	case patch.KindHunkHeader:
		return DiffLine{Content: v.Content, ChangeType: ChangeDivider}, true
	case patch.KindHeader, patch.KindNoNewline:
		return DiffLine{}, false
	}

	return line, true
}
