package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/yousysadmin/igit/internal/git"
)

// defaultContextLines is the `-U` value used when DiffSpec.Context is not set.
const defaultContextLines = 3

// DiffSpec selects which diff of one file the staging view shows.
type DiffSpec struct {
	Path      string
	OrigPath  string // previous path of a rename (staged side only)
	Cached    bool   // index vs HEAD instead of worktree vs index
	Untracked bool   // file is not in the index: diff against /dev/null
	Context   int    // unified context lines, <= 0 means defaultContextLines
}

// RangeDiff returns the raw diff of a ref range ("A..B"), covering every file
// it touches. Used for the diff of a commit or a stash entry. The range of a
// stash (see StashDiffRef) also covers the untracked files it saved.
func (g *Git) RangeDiff(ctx context.Context, ref string, contextLines int) (string, error) {
	read := func(ref string) (string, error) {
		args := git.DiffArgs("--no-textconv", "-M", contextLinesArg(contextLines), ref, "--")

		return g.Run(ctx, git.RunOpts{Background: true}, args...)
	}
	out, err := read(ref)
	if err != nil {
		return "", err
	}

	parent := untrackedParent(ref)
	if parent == "" {
		return out, nil
	}

	untracked := g.resolve(ctx, parent)
	if untracked == "" {
		return out, nil
	}

	more, err := read(emptyTreeFor(untracked) + ".." + untracked)

	return out + more, err
}

// StagingDiff returns the raw unified diff for spec. The text keeps every byte
// git printed (CRLF, trailing whitespace, "\ No newline" markers) so the patch
// package can re-emit selected lines for `git apply`.
func (g *Git) StagingDiff(ctx context.Context, spec DiffSpec) (string, error) {
	contextArg := contextLinesArg(spec.Context)
	if spec.Untracked {
		// --no-index exits 1 for a missing file too, with an empty diff
		if _, err := os.Stat(filepath.Join(g.WorkDir(), spec.Path)); err != nil {
			return "", fmt.Errorf("untracked file %s: %w", spec.Path, err)
		}

		return g.NewFileDiff(ctx, spec.Path, contextArg)
	}

	args := git.DiffArgs("--no-textconv", contextArg)
	switch {
	case spec.Cached && spec.OrigPath != "" && spec.OrigPath != spec.Path:
		args = append(args, "--cached", "-M", "--", spec.OrigPath, spec.Path)
	case spec.Cached:
		args = append(args, "--cached", "--", spec.Path)
	default:
		args = append(args, "--ours", "--", spec.Path)
	}

	return g.WorktreeDiff(ctx, spec.Path, args)
}

// contextLinesArg returns the -U option for n lines of context.
func contextLinesArg(n int) string {
	if n <= 0 {
		n = defaultContextLines
	}

	return "-U" + strconv.Itoa(n)
}
