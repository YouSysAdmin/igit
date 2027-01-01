package gitops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
)

func TestStash_e2e(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	ctx := t.Context()

	entries, err := g.Stashes(ctx)
	require.NoError(t, err)
	assert.Empty(t, entries)

	writeRepoFile(t, dir, "a.txt", "one\nSTASHED\nthree\n")
	writeRepoFile(t, dir, "u.txt", "untracked\n")
	require.NoError(t, g.StashPush(ctx, StashPushOpts{Message: "wip one", IncludeUntracked: true}))
	assert.Empty(t, statusMap(t, g), "everything stashed")

	writeRepoFile(t, dir, "a.txt", "one\nSECOND\nthree\n")
	require.NoError(t, g.StashPush(ctx, StashPushOpts{Message: "wip two"}))

	entries, err = g.Stashes(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, 0, entries[0].Index)
	assert.Equal(t, "stash@{0}", entries[0].Ref())
	assert.Contains(t, entries[0].Message, "wip two")
	assert.Equal(t, 1, entries[1].Index)
	assert.Contains(t, entries[1].Message, "wip one")
	assert.Len(t, entries[0].Hash, 40)
	assert.False(t, entries[0].Time.IsZero())

	files, err := g.StashFiles(ctx, entries[1].Hash)
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "a.txt", Status: git.FileModified}, {Path: "u.txt", Status: git.FileUntracked}}, files)
	// the review renderer reads a stash file diff through the A..B ref
	lines, err := git.NewGit(dir).FileDiff(git.FileDiffRequest{Ref: entries[1].DiffRef(), Path: "a.txt", ContextLines: 3})
	require.NoError(t, err)
	var added []string
	for _, l := range lines {
		if l.ChangeType == git.ChangeAdd {
			added = append(added, l.Content)
		}
	}

	assert.Equal(t, []string{"STASHED"}, added)

	require.NoError(t, g.StashApply(ctx, 0, stashHash(t, g, 0)))
	assert.Equal(t, " M", statusMap(t, g)["a.txt"].ShortStatus())
	entries, _ = g.Stashes(ctx)
	assert.Len(t, entries, 2, "apply keeps the entry")
	require.NoError(t, g.Discard(ctx, statusMap(t, g)["a.txt"], DiscardUnstaged, false))
	require.NoError(t, g.StashDrop(ctx, 0, stashHash(t, g, 0)))
	entries, _ = g.Stashes(ctx)
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].Message, "wip one")
	require.NoError(t, g.StashPop(ctx, 0, stashHash(t, g, 0)))
	st := statusMap(t, g)
	assert.Equal(t, " M", st["a.txt"].ShortStatus())
	assert.True(t, st["u.txt"].Untracked)
	entries, _ = g.Stashes(ctx)
	assert.Empty(t, entries)

	require.Error(t, g.StashPop(ctx, 7, "missing"))

	if g.StashStagedSupported(ctx) {
		require.NoError(t, g.StageFiles(ctx, []string{"a.txt"}))
		writeRepoFile(t, dir, "u.txt", "untracked edited\n")
		require.NoError(t, g.StashPush(ctx, StashPushOpts{Message: "index only", Staged: true}))
		st = statusMap(t, g)
		assert.False(t, st["a.txt"].HasStaged(), "index change stashed")
		assert.True(t, st["u.txt"].Untracked, "untracked file untouched by --staged")
		require.NoError(t, g.StashPop(ctx, 0, stashHash(t, g, 0)))
		// pop restores the change to the worktree. commit an unrelated file, stage
		// a.txt again, edit the other file and stash only the worktree part
		writeRepoFile(t, dir, "b.txt", "b\n")
		gitRun(t, dir, "add", "b.txt")
		gitRun(t, dir, "commit", "-q", "-m", "b", "--", "b.txt")
		require.NoError(t, g.StageFiles(ctx, []string{"a.txt"}))
		writeRepoFile(t, dir, "b.txt", "B\n")
		require.NoError(t, g.StashPush(ctx, StashPushOpts{KeepIndex: true}))
		st = statusMap(t, g)
		assert.Equal(t, "M ", st["a.txt"].ShortStatus(), "--keep-index leaves the index")
		_, stillDirty := st["b.txt"]
		assert.False(t, stillDirty, "worktree-only change was stashed")
	}
}

func TestParseStashList(t *testing.T) {
	out := "stash@{0}\x1fabc\x1f1700000000\x1fOn main: wip\x00stash@{1}\x1fdef\x1f1600000000\x1fWIP on main: init\x00"
	entries, err := parseStashList(out)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, StashEntry{Index: 0, Hash: "abc", Time: entries[0].Time, Message: "On main: wip"}, entries[0])
	assert.Equal(t, int64(1700000000), entries[0].Time.Unix())
	assert.Equal(t, 1, entries[1].Index)
	_, err = parseStashList("garbage\x00")
	require.Error(t, err)
	_, err = parseStashList("stash@{x}\x1fabc\x1f1\x1fm\x00")
	require.Error(t, err)
	_, err = parseStashList("nobrace\x1fabc\x1f1\x1fm\x00")
	require.Error(t, err)
	entries, err = parseStashList("")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestBranches_e2e(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	ctx := t.Context()

	require.NoError(t, g.CreateBranch(ctx, "feature", "", true))
	writeRepoFile(t, dir, "f.txt", "f\n")
	gitRun(t, dir, "add", "f.txt")
	gitRun(t, dir, "commit", "-q", "-m", "feature work")
	require.NoError(t, g.CreateBranch(ctx, "side", "main", false))

	branches, err := g.Branches(ctx)
	require.NoError(t, err)
	names := make([]string, 0, len(branches))
	var head string
	for _, b := range branches {
		names = append(names, b.Name)
		if b.Head {
			head = b.Name
		}

		assert.False(t, b.Remote)
		assert.NotEmpty(t, b.Hash)
		assert.False(t, b.Date.IsZero())
	}

	assert.ElementsMatch(t, []string{"main", "feature", "side"}, names)
	assert.Equal(t, "feature", head)
	assert.Equal(t, "feature", names[0], "most recent commit first")
	assert.Equal(t, "feature work", branches[0].Subject)

	// merge feature into main with fast-forward only
	require.NoError(t, g.Checkout(ctx, "main"))
	require.NoError(t, g.Merge(ctx, "feature", MergeOpts{FFOnly: true}))
	assert.Equal(t, gitOut(t, dir, "rev-parse", "feature"), gitOut(t, dir, "rev-parse", "main"))

	require.NoError(t, g.RenameBranch(ctx, "side", "renamed"))
	require.NoError(t, g.DeleteBranch(ctx, "renamed", false))
	require.NoError(t, g.DeleteBranch(ctx, "feature", false))
	branches, _ = g.Branches(ctx)
	require.Len(t, branches, 1)
	assert.Equal(t, "main", branches[0].Name)

	// unmerged branch needs force
	require.NoError(t, g.CreateBranch(ctx, "dangling", "", true))
	writeRepoFile(t, dir, "d.txt", "d\n")
	gitRun(t, dir, "add", "d.txt")
	gitRun(t, dir, "commit", "-q", "-m", "dangling")
	require.NoError(t, g.Checkout(ctx, "main"))
	require.Error(t, g.DeleteBranch(ctx, "dangling", false))
	require.NoError(t, g.DeleteBranch(ctx, "dangling", true))

	// local changes in the way are not overwritten
	writeRepoFile(t, dir, "a.txt", "dirty\n")
	require.NoError(t, g.CreateBranch(ctx, "other", "", false))
	gitRun(t, dir, "commit", "-q", "-am", "main moves")
	writeRepoFile(t, dir, "a.txt", "dirtier\n")
	require.Error(t, g.Checkout(ctx, "other"), "conflicting local edit")

	remotes, err := g.Remotes(ctx)
	require.NoError(t, err)
	assert.Empty(t, remotes)
}

func TestBranches_remoteTracking_e2e(t *testing.T) {
	origin := setupRepo(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitRun(t, filepath.Dir(clone), "clone", "-q", origin.WorkDir(), clone)
	gitRun(t, clone, "config", "user.email", "t@e.com")
	gitRun(t, clone, "config", "user.name", "T")
	g := New(clone)
	ctx := t.Context()
	writeRepoFile(t, clone, "b.txt", "b\n")
	gitRun(t, clone, "add", "b.txt")
	gitRun(t, clone, "commit", "-q", "-m", "ahead")

	branches, err := g.Branches(ctx)
	require.NoError(t, err)
	var local, remote []Branch
	for _, b := range branches {
		if b.Remote {
			remote = append(remote, b)
		} else {
			local = append(local, b)
		}
	}

	require.Len(t, local, 1)
	assert.Equal(t, "origin/main", local[0].Upstream)
	assert.Equal(t, 1, local[0].Ahead)
	assert.Equal(t, 0, local[0].Behind)
	require.Len(t, remote, 1, "origin/HEAD symref is skipped")
	assert.Equal(t, "origin/main", remote[0].Name)

	remotes, err := g.Remotes(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"origin"}, remotes)

	require.NoError(t, g.CreateBranch(ctx, "topic", "", true))
	require.NoError(t, g.SetUpstream(ctx, "topic", "origin", "main"))
	branches, _ = g.Branches(ctx)
	for _, b := range branches {
		if b.Name == "topic" {
			assert.Equal(t, "origin/main", b.Upstream)
		}
	}

	// push through the interactive command, then the remote has the branch
	cmd := g.PushCmd(PushOpts{Remote: "origin", SetUpstream: true})
	assert.Equal(t, []string{"git", "push", "--set-upstream", "origin", "HEAD"}, cmd.Args)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	originBranches, _ := origin.Branches(ctx)
	names := make([]string, 0, len(originBranches))
	for _, b := range originBranches {
		names = append(names, b.Name)
	}

	assert.Contains(t, names, "topic")

	fetch := g.FetchCmd(true, true)
	assert.Equal(t, []string{"git", "fetch", "--no-write-fetch-head", "--all", "--prune"}, fetch.Args)
	out, err = fetch.CombinedOutput()
	require.NoError(t, err, string(out))
	pull := g.PullCmd()
	assert.Equal(t, []string{"git", "pull", "--no-edit"}, pull.Args)
	assert.Contains(t, pull.Env, "GIT_SEQUENCE_EDITOR=:")
	assert.Equal(t, []string{"git", "push", "--force-with-lease", "origin", "HEAD"}, g.PushCmd(PushOpts{Remote: "origin", ForceWithLease: true}).Args)
	assert.Equal(t, []string{"git", "push"}, g.PushCmd(PushOpts{}).Args)
}

func TestParseBranches(t *testing.T) {
	out := strings.Join([]string{
		"*\x1frefs/heads/main\x1fmain\x1forigin/main\x1f[ahead 2, behind 1]\x1fabc123\x1f1700000000\x1fsubject one\x1f",
		" \x1frefs/heads/gone\x1fgone\x1forigin/gone\x1f[gone]\x1fdef456\x1f1600000000\x1fold\x1f",
		" \x1frefs/remotes/origin/HEAD\x1forigin/HEAD\x1f\x1f\x1fabc123\x1f1700000000\x1fsubject one\x1frefs/remotes/origin/main",
		" \x1frefs/remotes/origin/main\x1forigin/main\x1f\x1f\x1fabc123\x1f1700000000\x1fsubject one\x1f",
		"short\x1fline",
	}, "\n") + "\n"
	bs := parseBranches(out)
	require.Len(t, bs, 3)
	assert.Equal(t, Branch{Name: "main", Upstream: "origin/main", Hash: "abc123", Subject: "subject one", Ahead: 2, Behind: 1, Head: true, Date: bs[0].Date}, bs[0])
	assert.True(t, bs[1].UpstreamGone)
	assert.Equal(t, "origin/main", bs[2].Name)
	assert.True(t, bs[2].Remote)
	assert.Empty(t, parseBranches(""))
}

func TestLog_e2e(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	ctx := t.Context()
	writeRepoFile(t, dir, "a.txt", "one\nTWO\nthree\n")
	gitRun(t, dir, "commit", "-q", "-am", "second commit", "-m", "with a body\nsecond line")
	gitRun(t, dir, "tag", "v1")

	commits, err := g.Log(ctx, "", 0)
	require.NoError(t, err)
	require.Len(t, commits, 2)
	assert.Equal(t, "second commit", commits[0].Subject)
	assert.Equal(t, "with a body\nsecond line", commits[0].Body)
	assert.Empty(t, commits[1].Body)
	assert.Equal(t, "Test", commits[0].Author)
	assert.Equal(t, "test@example.com", commits[0].Email)
	assert.Len(t, commits[0].Hash, 40)
	assert.Equal(t, commits[0].Hash[:7], commits[0].ShortHash[:7])
	assert.Equal(t, []string{commits[1].Hash}, commits[0].Parents)
	assert.ElementsMatch(t, []string{"main", "v1"}, commits[0].Refs)
	assert.Empty(t, commits[1].Parents)
	assert.Equal(t, commits[1].Hash+".."+commits[0].Hash, commits[0].DiffRef())
	assert.Equal(t, emptyTree+".."+commits[1].Hash, commits[1].DiffRef(), "root commit diffs against the empty tree")

	files, err := g.CommitFiles(ctx, commits[0].Hash)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt"}, git.FileEntryPaths(files))
	files, err = g.CommitFiles(ctx, commits[1].Hash)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt"}, git.FileEntryPaths(files), "--root lists the root commit's files")

	// the review renderer shows a commit file through the parent..hash ref
	lines, err := git.NewGit(dir).FileDiff(git.FileDiffRequest{Ref: commits[0].DiffRef(), Path: "a.txt", ContextLines: 3})
	require.NoError(t, err)
	var added []string
	for _, l := range lines {
		if l.ChangeType == git.ChangeAdd {
			added = append(added, l.Content)
		}
	}

	assert.Equal(t, []string{"TWO"}, added)

	limited, err := g.Log(ctx, "HEAD", 1)
	require.NoError(t, err)
	assert.Len(t, limited, 1)
	_, err = g.Log(ctx, "nope-ref", 5)
	require.Error(t, err)
}

func TestLog_unborn_e2e(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gitRun(t, dir, "init", "-q", "-b", "main")
	commits, err := New(dir).Log(t.Context(), "", 10)
	require.NoError(t, err)
	assert.Empty(t, commits)
}

// commitFile writes one file and commits it.
func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	writeRepoFile(t, dir, name, content)
	gitRun(t, dir, "add", "--", name)
	gitRun(t, dir, "commit", "-q", "-m", "change "+name)
}

func TestCommitFiles_mergeCommit(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	gitRun(t, dir, "config", "log.showRoot", "false")
	gitRun(t, dir, "checkout", "-q", "-b", "side")
	commitFile(t, dir, "side.txt", "s\n")
	gitRun(t, dir, "checkout", "-q", "main")
	commitFile(t, dir, "main.txt", "m\n")
	require.NoError(t, g.Merge(t.Context(), "side", MergeOpts{}))

	files, err := g.CommitFiles(t.Context(), "HEAD")
	require.NoError(t, err)
	assert.Equal(t, []git.FileEntry{{Path: "side.txt", Status: git.FileAdded}}, files, "what the merge brought in")

	files, err = g.CommitFiles(t.Context(), "HEAD~2")
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt"}, git.FileEntryPaths(files), "the root commit lists its files whatever log.showRoot says")
}

func TestMerge_conflictErrorSaysSo(t *testing.T) {
	g := setupConflict(t)
	gitRun(t, g.WorkDir(), "merge", "--abort")
	branches, err := g.Branches(t.Context())
	require.NoError(t, err)
	for _, b := range branches {
		if !b.Head {
			err = g.Merge(t.Context(), b.Name, MergeOpts{})
		}
	}

	require.ErrorContains(t, err, "Automatic merge failed")
	gitErr, ok := errors.AsType[*git.Error](err)
	require.True(t, ok)
	assert.Contains(t, gitErr.Detail(), "both.txt", "the detail names the conflicted file")
}

func TestStash_untrackedFilesAreShown(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	writeRepoFile(t, dir, "u.txt", "untracked\n")
	require.NoError(t, g.StashPush(t.Context(), StashPushOpts{IncludeUntracked: true}))

	stashes, err := g.Stashes(t.Context())
	require.NoError(t, err)
	require.Len(t, stashes, 1)
	raw, err := g.RangeDiff(t.Context(), stashes[0].DiffRef(), 3)
	require.NoError(t, err)
	assert.Contains(t, raw, "+++ b/u.txt")
	assert.Contains(t, raw, "+untracked")

	lines, err := git.NewGit(dir).FileDiff(git.FileDiffRequest{Ref: StashUntrackedDiffRef(stashes[0].DiffRef()), Path: "u.txt", ContextLines: 3})
	require.NoError(t, err)
	require.Len(t, lines, 1)
	assert.Equal(t, "untracked", lines[0].Content)
	assert.Empty(t, StashUntrackedDiffRef("main~1..main"))
}

func TestBranches_sharingTheirNameWithATag(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	gitRun(t, dir, "tag", "v1")
	gitRun(t, dir, "checkout", "-q", "-b", "v1")
	commitFile(t, dir, "v1.txt", "v\n")
	gitRun(t, dir, "checkout", "-q", "main")

	branches, err := g.Branches(t.Context())
	require.NoError(t, err)
	names := make([]string, 0, len(branches))
	for _, b := range branches {
		names = append(names, b.Name)
	}

	assert.ElementsMatch(t, []string{"main", "v1"}, names)

	require.NoError(t, g.Merge(t.Context(), "v1", MergeOpts{}))
	assert.FileExists(t, filepath.Join(dir, "v1.txt"), "the branch is merged, not the tag")
	require.NoError(t, g.Checkout(t.Context(), "v1"))
	assert.Equal(t, "refs/heads/v1\n", gitOut(t, dir, "symbolic-ref", "HEAD"))
}

func TestRefNamedLikeAPath(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	commitFile(t, dir, "docs/a", "a\n")
	gitRun(t, dir, "branch", "docs")
	writeRepoFile(t, dir, "docs/a", "work\n")

	files, err := git.NewGit(dir).ChangedFiles("docs", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"docs/a"}, git.FileEntryPaths(files))
	_, err = g.Log(t.Context(), "docs", 1)
	require.NoError(t, err)
	_, err = g.RangeDiff(t.Context(), "docs", 3)
	require.NoError(t, err)

	gitRun(t, dir, "branch", "-D", "docs")
	require.Error(t, g.Checkout(t.Context(), "docs"), "a branch deleted meanwhile is not taken for the path")
	assert.Equal(t, "work\n", readFile(t, g, "docs/a"))
}

func TestCheckoutRemote_branchOfTwoRemotes(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	gitRun(t, dir, "update-ref", "refs/remotes/origin/docs", "HEAD")
	commitFile(t, dir, "docs/a", "a\n")
	gitRun(t, dir, "update-ref", "refs/remotes/up/docs", "HEAD")
	for _, remote := range []string{"origin", "up"} {
		gitRun(t, dir, "remote", "add", remote, "/nowhere")
	}

	writeRepoFile(t, dir, "docs/a", "precious\n")

	require.NoError(t, g.CheckoutRemote(t.Context(), "up/docs"))
	assert.Equal(t, "refs/heads/docs\n", gitOut(t, dir, "symbolic-ref", "HEAD"))
	assert.Equal(t, "precious\n", readFile(t, g, "docs/a"))
}

func TestHooksSeeDefaultPathspecs(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	gitRun(t, dir, "branch", "side")
	hook := filepath.Join(dir, ".git", "hooks", "post-checkout")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o700))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\ngit ls-files -- '*.txt' > .git/seen\n"), 0o700)) //nolint:gosec // hook must be executable

	require.NoError(t, g.Checkout(t.Context(), "side"))
	assert.Equal(t, "a.txt\n", readFile(t, g, ".git/seen"))
}

func TestInProgress_cherryPickSequenceAfterManualCommit(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	gitRun(t, dir, "checkout", "-q", "-b", "side")
	commitFile(t, dir, "a.txt", "side\n")
	commitFile(t, dir, "next.txt", "n\n")
	gitRun(t, dir, "checkout", "-q", "main")
	commitFile(t, dir, "a.txt", "main\n")
	_, err := g.Run(t.Context(), git.RunOpts{}, "cherry-pick", "main..side")
	require.Error(t, err)
	commitFile(t, dir, "a.txt", "resolved\n")

	assert.Equal(t, StateCherryPick, g.InProgress(t.Context()).State)
	require.NoError(t, g.AbortOperation(t.Context(), StateCherryPick))
	assert.Equal(t, StateNone, g.InProgress(t.Context()).State)
}

func TestInProgress_applyingPatches(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	commitFile(t, dir, "a.txt", "patched\n")
	mail := gitOut(t, dir, "format-patch", "-1", "--stdout")
	gitRun(t, dir, "reset", "-q", "--hard", "HEAD^")
	commitFile(t, dir, "a.txt", "other\n")
	_, err := g.Run(t.Context(), git.RunOpts{Stdin: strings.NewReader(mail)}, "am")
	require.Error(t, err)

	op := g.InProgress(t.Context())
	assert.Equal(t, StateApplying, op.State)
	require.NoError(t, g.AbortOperation(t.Context(), op.State))
	assert.False(t, g.InProgress(t.Context()).Active())
}

// stashHash returns the commit hash behind stash@{index}.
func stashHash(t *testing.T, g *Git, index int) string {
	t.Helper()
	entries, err := g.Stashes(t.Context())
	require.NoError(t, err)
	require.Greater(t, len(entries), index)

	return entries[index].Hash
}

func TestGit_StashOpsRefuseAShiftedIndex(t *testing.T) {
	ops := map[string]func(g *Git, hash string) error{
		"pop":   func(g *Git, hash string) error { return g.StashPop(t.Context(), 0, hash) },
		"apply": func(g *Git, hash string) error { return g.StashApply(t.Context(), 0, hash) },
		"drop":  func(g *Git, hash string) error { return g.StashDrop(t.Context(), 0, hash) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			g := setupRepo(t)
			dir := g.WorkDir()
			writeRepoFile(t, dir, "a.txt", "old\n")
			require.NoError(t, g.StashPush(t.Context(), StashPushOpts{Message: "old"}))
			old := stashHash(t, g, 0)
			writeRepoFile(t, dir, "a.txt", "new\n")
			require.NoError(t, g.StashPush(t.Context(), StashPushOpts{Message: "new"}))

			require.ErrorContains(t, op(g, old), "no longer the selected stash")
			entries, err := g.Stashes(t.Context())
			require.NoError(t, err)
			assert.Len(t, entries, 2, "neither stash is touched")
			assert.Empty(t, statusMap(t, g), "nothing is applied")
		})
	}
}
