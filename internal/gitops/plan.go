package gitops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/patch"
	"github.com/yousysadmin/igit/internal/stageplan"
)

// ApplyPlan stages a review stage plan: whole-file marks become `git add`,
// range marks become partial patches applied to the index. A file whose diff
// changed since it was marked (hash mismatch) or whose apply fails is reported
// in Result.Skipped and left untouched. The other files still go through. The
// returned error covers only failures that stop the whole run, such as reading
// the status.
func (g *Git) ApplyPlan(ctx context.Context, plan *stageplan.Plan) (stageplan.Result, error) {
	var res stageplan.Result
	if plan == nil || plan.Empty() {
		return res, nil
	}

	st, err := g.Status(ctx)
	if err != nil {
		return res, err
	}

	untracked := map[string]bool{}
	for _, f := range st.Files {
		if f.Untracked {
			untracked[f.Path] = true
		}
	}

	for _, path := range plan.Files() {
		marks, _ := plan.Marks(path)
		if marks.Whole {
			if err := g.stageWhole(ctx, path, marks.OldPath); err != nil {
				res.Skipped = append(res.Skipped, stageplan.Skipped{Path: path, Reason: err.Error()})
				continue
			}

			res.Staged = append(res.Staged, path)
			continue
		}

		if err := g.applyRanges(ctx, path, marks, untracked[path]); err != nil {
			res.Skipped = append(res.Skipped, stageplan.Skipped{Path: path, Reason: err.Error()})
			continue
		}

		res.Staged = append(res.Staged, path)
	}

	return res, nil
}

// errPlanDrift is reported when a marked block no longer matches the diff.
var errPlanDrift = errors.New("diff changed since it was marked")

// stageWhole stages path and, for a rename, the deletion of its origin. An
// origin that is back on disk is a file of its own again and stays as it is.
func (g *Git) stageWhole(ctx context.Context, path, oldPath string) error {
	if err := g.StageFiles(ctx, []string{path}); err != nil {
		return err
	}

	if oldPath == "" {
		return nil
	}

	if _, err := os.Lstat(filepath.Join(g.WorkDir(), oldPath)); err == nil {
		return nil
	}

	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, "rm", "--cached", "-q", "--ignore-unmatch", "--", oldPath)

	return err
}

// applyRanges stages the marked ranges of one file from its current worktree diff.
func (g *Git) applyRanges(ctx context.Context, path string, marks stageplan.FileMarks, isUntracked bool) error {
	raw, err := g.rangesDiff(ctx, path, marks.OldPath, isUntracked)
	if err != nil {
		return err
	}

	p, err := patch.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse diff of %s: %w", path, err)
	}

	var indices []int
	for _, r := range marks.Ranges {
		idx, changes := selectRange(p, r)
		if len(idx) == 0 || stageplan.HashLines(changes) != r.Hash {
			return errPlanDrift
		}

		indices = append(indices, idx...)
	}

	return g.ApplyLines(ctx, LineRequest{Raw: raw, Path: path, Indices: indices, Op: StageLines})
}

// rangesDiff returns the diff the ranges of path were marked in. The review
// shows a rename against its origin, so that is the diff to select from. When
// git no longer pairs the two files the line numbers mean something else.
func (g *Git) rangesDiff(ctx context.Context, path, oldPath string, isUntracked bool) (string, error) {
	if oldPath == "" {
		return g.StagingDiff(ctx, DiffSpec{Path: path, Untracked: isUntracked})
	}

	raw, err := git.NewGit(g.WorkDir()).UntrackedRenameDiff(oldPath, path, "--no-textconv", contextLinesArg(0))
	if err != nil {
		return "", err //nolint:wrapcheck // the message already names the file
	}

	if !strings.Contains(raw, "\nrename from ") {
		return "", errPlanDrift
	}

	return raw, nil
}

// selectRange returns the patch line indices of the changes inside r, plus
// the same lines as DiffLines for hashing.
func selectRange(p *patch.Patch, r stageplan.Range) (indices []int, changes []git.DiffLine) {
	for _, v := range p.ViewLines() {
		changed := v.Kind == patch.KindAddition || v.Kind == patch.KindDeletion
		if !changed || !r.Covers(v.OldNum, v.NewNum) {
			continue
		}

		if line, ok := git.DiffLineFromPatch(v); ok {
			indices = append(indices, v.PatchIdx)
			changes = append(changes, line)
		}
	}

	return indices, changes
}
