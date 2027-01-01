package gitops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yousysadmin/igit/internal/fsutil"
	"github.com/yousysadmin/igit/internal/git"
)

// StageFiles adds paths to the index (`git add`). Untracked files become tracked.
func (g *Git) StageFiles(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, append([]string{"add", "--"}, paths...)...)

	return err
}

// ResolveConflict settles an unmerged path by taking one side whole and
// marking it resolved. A side that deleted the file has no version of it, taking
// that side deletes the file. Otherwise the checkout writes the chosen stage into
// the working tree and the add removes the path from the unmerged list.
func (g *Git) ResolveConflict(ctx context.Context, path string, ours bool) error {
	side, stage := "--theirs", "3"
	if ours {
		side, stage = "--ours", "2"
	}

	stages, err := g.unmergedStages(ctx, path)
	if err != nil {
		return err
	}

	if len(stages) > 0 && !slices.Contains(stages, stage) {
		_, err = g.Run(ctx, git.RunOpts{RetryLocked: true}, "rm", "-q", "--force", "--", path)

		return err
	}

	if _, err = g.Run(ctx, git.RunOpts{RetryLocked: true}, "checkout", side, "--", path); err != nil {
		return err
	}

	return g.StageFiles(ctx, []string{path})
}

// unmergedStages returns the index stages of an unmerged path: 1 for the base,
// 2 for our side, 3 for theirs. A path without a conflict has none.
func (g *Git) unmergedStages(ctx context.Context, path string) ([]string, error) {
	out, err := g.Run(ctx, git.RunOpts{Background: true}, "ls-files", "-u", "-z", "--", path)
	if err != nil {
		return nil, err
	}

	var stages []string
	for entry := range strings.SplitSeq(out, "\x00") {
		// "<mode> <object> <stage>\t<path>"
		if info, _, ok := strings.Cut(entry, "\t"); ok {
			stages = append(stages, info[len(info)-1:])
		}
	}

	return stages, nil
}

// RestoreConflict puts one path's merge conflict back, undoing the staging
// that marked it resolved. Restored is false for a path that never conflicted.
// Its conflict record is asked for first: `git checkout -m` on a path without one
// writes the staged version over the worktree file.
func (g *Git) RestoreConflict(ctx context.Context, path string) (restored bool, err error) {
	record, err := g.Run(ctx, git.RunOpts{Background: true}, "ls-files", "--resolve-undo", "-z", "--", path)
	if err != nil || record == "" {
		return false, err
	}

	_, err = g.Run(ctx, git.RunOpts{RetryLocked: true}, "checkout", "-m", "--", path)

	return err == nil, err
}

// UnstageDuringMerge undoes the staging of one entry while a merge, rebase or
// cherry-pick is in progress. A path that was a resolved conflict gets its
// conflict back, which is the real inverse of marking it resolved. Any other
// staged path is unstaged the ordinary way.
func (g *Git) UnstageDuringMerge(ctx context.Context, f StatusEntry, unborn bool) error {
	restored, err := g.RestoreConflict(ctx, f.Path)
	if err != nil || restored {
		return err
	}

	return g.UnstageFiles(ctx, f.StagedPaths(), unborn)
}

// StageAll stages every change including untracked files (`git add -A`).
func (g *Git) StageAll(ctx context.Context) error {
	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, "add", "-A")

	return err
}

// UnstageFiles resets paths in the index to HEAD. On an unborn branch there is
// no HEAD to reset to, so the entries are removed from the index instead.
func (g *Git) UnstageFiles(ctx context.Context, paths []string, unborn bool) error {
	if len(paths) == 0 {
		return nil
	}

	if unborn {
		_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, append([]string{"rm", "--cached", "-q", "--force", "-r", "--"}, paths...)...)

		return err
	}

	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, append([]string{"reset", "-q", "HEAD", "--"}, paths...)...)

	return err
}

// UnstageAll empties the index changes (`git reset`).
func (g *Git) UnstageAll(ctx context.Context, unborn bool) error {
	if unborn {
		_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, "rm", "--cached", "-q", "--force", "-r", "--", ".")

		return err
	}

	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, "reset", "-q")

	return err
}

// DiscardScope selects how much of a file's changes Discard throws away.
type DiscardScope int

// Discard scopes.
const (
	DiscardUnstaged DiscardScope = iota // worktree changes only, the index is kept
	DiscardAll                          // index and worktree back to HEAD
)

// ErrNestedRepo is returned instead of deleting a directory that is a git
// repository of its own. Its history exists nowhere else.
var ErrNestedRepo = errors.New("is a git repository of its own, delete it by hand")

// Discard reverts a file. Untracked files are deleted from disk. DiscardUnstaged
// checks a tracked file out from the index. DiscardAll brings the file, and the
// origin of a staged rename, back to HEAD in the index and the worktree, which
// deletes a file HEAD does not have and drops both sides of a conflict.
func (g *Git) Discard(ctx context.Context, f StatusEntry, scope DiscardScope, unborn bool) error {
	if f.Untracked {
		return g.removeFromWorktree(f.Path)
	}

	// an intent-to-add file is nothing but an unstaged change
	if scope == DiscardUnstaged && f.Worktree != 'A' {
		return g.checkoutFromIndex(ctx, f.Path)
	}

	paths := f.StagedPaths()
	var restore, remove []string
	for _, path := range paths {
		inHead, err := g.inHead(ctx, path, unborn)
		if err != nil {
			return err
		}

		if inHead {
			restore = append(restore, path)
			continue
		}

		if g.isNestedRepo(path) {
			return fmt.Errorf("%s %w", path, ErrNestedRepo)
		}

		remove = append(remove, path)
	}

	if err := g.UnstageFiles(ctx, paths, unborn); err != nil {
		return err
	}

	for _, path := range remove {
		if err := g.removeFromWorktree(path); err != nil {
			return err
		}
	}

	return g.checkoutFromIndex(ctx, restore...)
}

// checkoutFromIndex writes the index version of paths into the worktree.
func (g *Git) checkoutFromIndex(ctx context.Context, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}

	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true}, append([]string{"checkout", "--"}, paths...)...)

	return err
}

// inHead reports whether HEAD has path.
func (g *Git) inHead(ctx context.Context, path string, unborn bool) (bool, error) {
	if unborn {
		return false, nil
	}

	out, err := g.Run(ctx, git.RunOpts{Background: true}, "ls-tree", "--name-only", "-z", "HEAD", "--", path)

	return out != "", err
}

// isNestedRepo reports whether path is a directory with a repository of its own.
func (g *Git) isNestedRepo(path string) bool {
	_, err := os.Lstat(filepath.Join(g.WorkDir(), path, ".git"))

	return err == nil
}

// removeFromWorktree deletes path (file or directory) after checking that it
// stays inside the working tree and is not a repository of its own.
func (g *Git) removeFromWorktree(path string) error {
	if rel, ok := fsutil.RelInside(g.WorkDir(), path); !ok || rel == "." {
		return fmt.Errorf("refusing to remove %q: outside the working tree", path)
	}

	if g.isNestedRepo(path) {
		return fmt.Errorf("%s %w", path, ErrNestedRepo)
	}

	if err := os.RemoveAll(filepath.Join(g.WorkDir(), path)); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}

	return nil
}
