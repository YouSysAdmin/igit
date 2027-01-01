package forge

import (
	"context"
	"fmt"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
)

// fetchRequest fetches the request head and its base branch from the remote
// that points at project, and records the remote on pr. headRef is the ref the
// service keeps the head under, kind the directory it is stored in next to the
// remote's branches. Nothing is checked out.
func fetchRequest(ctx context.Context, run Runner, dir string, pr *PullRequest, project, headRef, kind string) error {
	remote, matched := remoteFor(ctx, run, dir, project)
	refspecs := []string{
		fmt.Sprintf("+%s:refs/remotes/%s/%s/%d", headRef, remote, kind, pr.Number),
		fmt.Sprintf("+refs/heads/%s:refs/remotes/%s/%s", pr.BaseRef, remote, pr.BaseRef),
	}
	args := append([]string{"fetch", "--no-tags", "--no-write-fetch-head", remote}, refspecs...)

	_, err := run(ctx, dir, "git", "", args...)
	if err == nil && !matched {
		// origin was a guess, a renamed project or an aliased URL. Another
		// project can have a request of the same number, its head tells
		_, err = run(ctx, dir, "git", "", "cat-file", "-e", pr.HeadSHA+"^{commit}")
	}

	if err != nil {
		if !matched {
			return fmt.Errorf("fetch %s from %s, no git remote of this clone points at %s: %w", pr.requestName(), remote, project, err)
		}

		return fmt.Errorf("fetch %s from %s: %w", pr.requestName(), remote, err)
	}

	pr.Remote = remote

	return nil
}

// remoteFor picks the remote whose URL names the project path (owner/repo on
// GitHub, the full group path on GitLab). Without one it guesses origin and
// reports matched as false.
func remoteFor(ctx context.Context, run Runner, dir, project string) (remote string, matched bool) {
	out, err := run(ctx, dir, "git", "", "remote", "-v")
	if err != nil {
		return "origin", false
	}

	want := strings.ToLower(project)
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || (len(fields) == 3 && fields[2] != "(fetch)") {
			continue
		}

		url := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(fields[1], "/"), ".git"))
		if strings.HasSuffix(url, "/"+want) || strings.HasSuffix(url, ":"+want) {
			return fields[0], true
		}
	}

	return "origin", false
}

// setMergeBase works out the commit the review starts from.
func setMergeBase(ctx context.Context, run Runner, dir string, pr *PullRequest) error {
	out, err := run(ctx, dir, "git", "", "merge-base", pr.Remote+"/"+pr.BaseRef, pr.HeadSHA)
	if err != nil {
		return fmt.Errorf("merge base of %s and %s: %w", pr.BaseRef, pr.HeadSHA, err)
	}

	pr.MergeBase = strings.TrimSpace(out)
	if pr.MergeBase == "" {
		return fmt.Errorf("no merge base between %s and %s", pr.BaseRef, pr.requestName())
	}

	return nil
}

// ensureCommit turns rev into the full hash of a commit this clone can read.
// A commit no ref reaches, an older review after a force push, is fetched from
// the remote by object name, which the server only serves for a full hash.
func ensureCommit(ctx context.Context, run Runner, dir, remote, rev string) (string, error) {
	if sha, ok := localCommit(ctx, run, dir, rev); ok {
		return sha, nil
	}

	if remote != "" && isFullHash(rev) {
		// no refspec, so nothing lands under refs/ and the ref list stays clean.
		// Whether the server refused is what the second lookup tells
		_, _ = run(ctx, dir, "git", "", "fetch", "--no-tags", "--no-write-fetch-head", remote, rev)
		if sha, ok := localCommit(ctx, run, dir, rev); ok {
			return sha, nil
		}
	}

	return "", fmt.Errorf("cannot read commit %s in this clone", rev)
}

// localCommit is rev's full hash when the clone already has the object.
func localCommit(ctx context.Context, run Runner, dir, rev string) (string, bool) {
	out, err := run(ctx, dir, "git", "", "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", false
	}

	sha := strings.TrimSpace(out)

	return sha, sha != ""
}

// isFullHash reports whether sha is a complete object name, the only form a
// server serves by object name.
func isFullHash(sha string) bool {
	if len(sha) != 40 && len(sha) != 64 {
		return false
	}

	for _, c := range sha {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}

	return true
}

// rename is one file git paired under two names.
type rename struct {
	from string
	to   string
}

// renameTable reads which files were renamed between two commits, once per
// pair. A single-path diff cannot see a rename, the other name is missing.
type renameTable struct {
	run   Runner
	dir   string
	pairs map[[2]string][]rename
}

func newRenameTable(run Runner, dir string) *renameTable {
	return &renameTable{run: run, dir: dir, pairs: map[[2]string][]rename{}}
}

// between lists the renames from one commit to another. A failure reads as no
// renames: the diff of the file itself reports what is wrong.
func (t *renameTable) between(ctx context.Context, from, to string) []rename {
	key := [2]string{from, to}
	if r, done := t.pairs[key]; done {
		return r
	}

	out, err := t.run(ctx, t.dir, "git", "", "diff-tree", "-r", "-M", "-z", "--name-status", "--diff-filter=R", from, to)
	if err != nil {
		out = ""
	}

	// every rename is three fields: "R087", the old path, the new path
	var renames []rename
	fields := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		renames = append(renames, rename{from: fields[i+1], to: fields[i+2]})
	}

	t.pairs[key] = renames

	return renames
}

// origin is the name path had at from, path itself when it was not renamed.
func (t *renameTable) origin(ctx context.Context, from, to, path string) string {
	for _, r := range t.between(ctx, from, to) {
		if r.to == path {
			return r.from
		}
	}

	return path
}

// current is the name path has at to, path itself when it was not renamed.
func (t *renameTable) current(ctx context.Context, from, to, path string) string {
	for _, r := range t.between(ctx, from, to) {
		if r.from == path {
			return r.to
		}
	}

	return path
}

// readLineMap maps the line numbers of one file version onto another. The
// versions are named as blobs, so a rename needs no detection. Full context
// makes every surviving line a context row with both numbers, and no hunk
// arithmetic is needed.
func readLineMap(ctx context.Context, run Runner, dir, fromSHA, fromPath, toSHA, toPath string) (*lineMap, error) {
	args := git.DiffArgs("-U1000000", fromSHA+":"+fromPath, toSHA+":"+toPath)
	raw, err := run(ctx, dir, "git", "", args...)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", toPath, err)
	}

	return parseLineMap(raw)
}
