package gitops

import (
	"context"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
)

// git's well-known empty tree object in its two hash formats, the parent of a
// root commit for diff purposes.
const (
	emptyTree       = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	emptyTreeSHA256 = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
)

// emptyTreeFor returns the empty tree of the repository hash belongs to.
func emptyTreeFor(hash string) string {
	if len(hash) == len(emptyTreeSHA256) {
		return emptyTreeSHA256
	}

	return emptyTree
}

// Commit is one entry of the log.
type Commit git.LogRecord

// Message returns the full message: subject plus body when there is one.
func (c Commit) Message() string {
	if c.Body == "" {
		return c.Subject
	}

	return c.Subject + "\n\n" + c.Body
}

// DiffRef returns the "parent..hash" ref for showing the commit's changes in a
// FileDiffRequest. A root commit diffs against the empty tree.
func (c Commit) DiffRef() string {
	parent := emptyTreeFor(c.Hash)
	if len(c.Parents) > 0 {
		parent = c.Parents[0]
	}

	return parent + ".." + c.Hash
}

// Log returns up to limit commits reachable from ref ("" = HEAD), newest first.
func (g *Git) Log(ctx context.Context, ref string, limit int) ([]Commit, error) {
	if limit <= 0 {
		limit = 300
	}

	records, err := g.ReadLog(ctx, ref, limit)
	if isUnborn(err) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	commits := make([]Commit, 0, len(records))
	for _, rec := range records {
		commits = append(commits, Commit(rec))
	}

	return commits, nil
}

// CommitFiles lists the files a commit changed against its first parent.
func (g *Git) CommitFiles(ctx context.Context, hash string) ([]git.FileEntry, error) {
	// -m makes log show a merge at all, --first-parent limits it to one diff
	out, err := g.Run(ctx, git.RunOpts{Background: true}, "-c", "log.showRoot=true", "log", "-1", "-m", "--first-parent",
		"--no-show-signature", "--format=", "--name-status", "-M", "-z", hash, "--")
	if err != nil {
		return nil, err
	}

	return git.ParseNameStatus(strings.TrimLeft(out, "\x00\n")), nil
}
