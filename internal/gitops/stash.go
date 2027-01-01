package gitops

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yousysadmin/igit/internal/git"
)

// StashEntry is one line of `git stash list`.
type StashEntry struct {
	Index   int // N in stash@{N}
	Hash    string
	Time    time.Time
	Message string
}

// Ref returns the stash@{N} reference.
func (s StashEntry) Ref() string { return stashRef(s.Index) }

// StashPushOpts tunes `git stash push`.
type StashPushOpts struct {
	Message          string
	KeepIndex        bool // --keep-index: leave staged changes in the index
	IncludeUntracked bool // --include-untracked
	Staged           bool // --staged: stash only the index (git >= 2.35)
}

// Stashes lists the stash entries, newest first.
func (g *Git) Stashes(ctx context.Context) ([]StashEntry, error) {
	out, err := g.Run(ctx, git.RunOpts{Background: true}, "stash", "list", "-z", "--pretty=format:%gd%x1f%H%x1f%ct%x1f%gs")
	if err != nil {
		return nil, err
	}

	return parseStashList(out)
}

func parseStashList(out string) ([]StashEntry, error) {
	var entries []StashEntry
	for rec := range strings.SplitSeq(out, "\x00") {
		if rec == "" {
			continue
		}

		fields := strings.SplitN(rec, "\x1f", 4)
		if len(fields) < 4 {
			return nil, fmt.Errorf("stash list: malformed record %q", rec)
		}

		idx, err := parseStashIndex(fields[0])
		if err != nil {
			return nil, err
		}

		ts, _ := strconv.ParseInt(fields[2], 10, 64)
		entries = append(entries, StashEntry{Index: idx, Hash: fields[1], Time: time.Unix(ts, 0), Message: fields[3]})
	}

	return entries, nil
}

// parseStashIndex extracts N from "stash@{N}".
func parseStashIndex(ref string) (int, error) {
	start := strings.IndexByte(ref, '{')
	end := strings.IndexByte(ref, '}')
	if start < 0 || end < start {
		return 0, fmt.Errorf("stash list: malformed ref %q", ref)
	}

	n, err := strconv.Atoi(ref[start+1 : end])
	if err != nil {
		return 0, fmt.Errorf("stash list: malformed ref %q: %w", ref, err)
	}

	return n, nil
}

// StashPush saves the working tree (and index) into a new stash.
func (g *Git) StashPush(ctx context.Context, o StashPushOpts) error {
	args := []string{"stash", "push", "-q"}
	if o.KeepIndex {
		args = append(args, "--keep-index")
	}

	if o.IncludeUntracked {
		args = append(args, "--include-untracked")
	}

	if o.Staged {
		args = append(args, "--staged")
	}

	if o.Message != "" {
		args = append(args, "-m", o.Message)
	}

	_, err := g.Run(ctx, git.RunOpts{GlobPathspecs: true}, args...)

	return err
}

// checkStash fails unless stash@{index} is still the entry with the given
// commit hash. The index shifts whenever another entry is pushed or dropped,
// so an index read earlier may name a different stash by now.
func (g *Git) checkStash(ctx context.Context, index int, hash string) error {
	out, err := g.Run(ctx, git.RunOpts{Background: true}, "rev-parse", "--verify", stashRef(index))
	if err != nil {
		return err
	}

	if strings.TrimSpace(out) != hash {
		return fmt.Errorf("%s is no longer the selected stash, the stash list has changed", stashRef(index))
	}

	return nil
}

// StashPop applies stash@{index} and drops it, provided it is still the entry
// with the given commit hash.
func (g *Git) StashPop(ctx context.Context, index int, hash string) error {
	if err := g.checkStash(ctx, index, hash); err != nil {
		return err
	}

	_, err := g.Run(ctx, git.RunOpts{}, "stash", "pop", "-q", stashRef(index))

	return err
}

// StashApply applies stash@{index} and keeps it, provided it is still the entry
// with the given commit hash.
func (g *Git) StashApply(ctx context.Context, index int, hash string) error {
	if err := g.checkStash(ctx, index, hash); err != nil {
		return err
	}

	_, err := g.Run(ctx, git.RunOpts{}, "stash", "apply", "-q", stashRef(index))

	return err
}

// StashDrop deletes stash@{index}, provided it is still the entry with the
// given commit hash.
func (g *Git) StashDrop(ctx context.Context, index int, hash string) error {
	if err := g.checkStash(ctx, index, hash); err != nil {
		return err
	}

	_, err := g.Run(ctx, git.RunOpts{}, "stash", "drop", "-q", stashRef(index))

	return err
}

// StashFiles lists the files a stash touches, for the diff pane. The diff of
// one file is then read through the review renderer with StashEntry.DiffRef.
// hash is the entry's commit, which stays valid when the index shifts. Untracked
// files the stash saved come last with the status FileUntracked, their content
// is behind StashUntrackedDiffRef.
func (g *Git) StashFiles(ctx context.Context, hash string) ([]git.FileEntry, error) {
	out, err := g.Run(ctx, git.RunOpts{Background: true}, git.DiffArgs("--name-status", "-M", "-z", hash+"^", hash, "--")...)
	if err != nil {
		return nil, err
	}

	files := git.ParseNameStatus(out)
	untracked := g.resolve(ctx, hash+"^3")
	if untracked == "" {
		return files, nil
	}

	out, err = g.Run(ctx, git.RunOpts{Background: true}, "ls-tree", "-r", "--name-only", "-z", untracked)
	if err != nil {
		return nil, err
	}

	for path := range strings.SplitSeq(strings.TrimRight(out, "\x00"), "\x00") {
		files = append(files, git.FileEntry{Path: path, Status: git.FileUntracked})
	}

	return files, nil
}

// resolve returns the hash rev stands for, or an empty string when it names
// nothing.
func (g *Git) resolve(ctx context.Context, rev string) string {
	out, err := g.Run(ctx, git.RunOpts{Background: true}, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return ""
	}

	return strings.TrimSpace(out)
}

// DiffRef returns the "A..B" ref that shows the entry against its parent in a
// FileDiffRequest. It names the commit rather than the index, which shifts.
func (s StashEntry) DiffRef() string { return s.Hash + "^.." + s.Hash }

// StashUntrackedDiffRef turns the ref of StashEntry.DiffRef into the one that shows
// the untracked files of the same stash. Git keeps them in a third parent, a
// commit of its own. Returns an empty string for any other ref.
func StashUntrackedDiffRef(ref string) string {
	parent := untrackedParent(ref)
	if parent == "" {
		return ""
	}

	return emptyTreeFor(strings.TrimSuffix(parent, "^3")) + ".." + parent
}

// untrackedParent returns the commit holding a stash's untracked files for the
// ref StashEntry.DiffRef built, or an empty string for any other ref.
func untrackedParent(ref string) string {
	parent, stash, ok := strings.Cut(ref, "..")
	if !ok || parent != stash+"^" {
		return ""
	}

	return stash + "^3"
}

func stashRef(index int) string { return fmt.Sprintf("stash@{%d}", index) }

// StashStagedSupported reports whether `git stash push --staged` exists (git >= 2.35).
func (g *Git) StashStagedSupported(ctx context.Context) bool {
	return g.Supports(ctx, 2, 35)
}
