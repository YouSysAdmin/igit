package gitops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/yousysadmin/igit/internal/fsutil"
	"github.com/yousysadmin/igit/internal/git"
)

// CommitOpts tunes `git commit`.
type CommitOpts struct {
	Amend    bool // --amend
	NoEdit   bool // --no-edit (with Amend: keep the message)
	NoVerify bool // --no-verify: skip pre-commit and commit-msg hooks
	Signoff  bool // --signoff
}

func (o CommitOpts) args() []string {
	args := []string{"commit"}
	if o.Amend {
		args = append(args, "--amend")
	}

	if o.NoEdit {
		args = append(args, "--no-edit")
	}

	if o.NoVerify {
		args = append(args, "--no-verify")
	}

	if o.Signoff {
		args = append(args, "--signoff")
	}

	return args
}

// CommitEditorCmd returns an interactive `git commit` that opens the user's
// editor for the message. The caller runs it through tea.ExecProcess. When
// seed is non-empty it is written to a temp file and offered as the initial
// message (--edit --file). cleanup removes that file and is safe to call
// unconditionally.
func (g *Git) CommitEditorCmd(o CommitOpts, seed string) (cmd *exec.Cmd, cleanup func(), err error) {
	args := o.args()
	cleanup = func() {}
	if seed != "" {
		name, remove, ferr := messageFile(seed)
		if ferr != nil {
			return nil, cleanup, ferr
		}

		cleanup = remove
		args = append(args, "--edit", "--file="+name)
	}

	return g.Command(nil, args...), cleanup, nil
}

// messageFile writes a commit message to a temp file for git to read.
func messageFile(msg string) (name string, remove func(), err error) {
	name, err = fsutil.WriteTemp("igit-commit-msg-*.txt", []byte(msg))
	if err != nil {
		return "", nil, fmt.Errorf("commit message: %w", err)
	}

	return name, func() { _ = os.Remove(name) }, nil
}

// LastCommitMessage returns HEAD's full message, or "" on an unborn branch.
func (g *Git) LastCommitMessage(ctx context.Context) (string, error) {
	out, err := g.Run(ctx, git.RunOpts{Background: true}, "log", "-1", "--no-show-signature", "--pretty=%B")
	if err != nil {
		if isUnborn(err) {
			return "", nil
		}

		return "", err
	}

	return strings.TrimRight(out, "\n"), nil
}

// isUnborn reports whether err is git log refusing a branch without commits.
func isUnborn(err error) bool {
	return err != nil && strings.Contains(err.Error(), "does not have any commits")
}

// CommitMessages returns the messages of the n most recent commits, newest
// first, for the commit prompt's history. An unborn branch yields none.
func (g *Git) CommitMessages(ctx context.Context, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}

	out, err := g.Run(ctx, git.RunOpts{Background: true}, "log", "-n", strconv.Itoa(n), "--no-show-signature", "-z", "--pretty=format:%B")
	if err != nil {
		if isUnborn(err) {
			return nil, nil
		}

		return nil, err
	}

	var msgs []string
	for m := range strings.SplitSeq(out, "\x00") {
		if m = strings.TrimRight(m, "\n"); m != "" {
			msgs = append(msgs, m)
		}
	}

	return msgs, nil
}

// HasStagedChanges reports whether the index differs from HEAD. On an unborn
// branch it reports whether the index has any entry.
func (g *Git) HasStagedChanges(ctx context.Context) (bool, error) {
	names, err := g.Run(ctx, git.RunOpts{Background: true}, git.DiffArgs("--cached", "--name-only")...)
	if err != nil {
		return false, err
	}

	return names != "", nil
}

// CommitFileCmd returns an interactive `git commit -F <tmp>` that records msg
// without opening an editor but with the terminal attached, so hook output and
// a GPG passphrase prompt reach the user. The message is cleaned up as
// whitespace only, so lines starting with # survive. cleanup removes the temp
// file.
func (g *Git) CommitFileCmd(o CommitOpts, msg string) (cmd *exec.Cmd, cleanup func(), err error) {
	name, cleanup, err := messageFile(msg)
	if err != nil {
		return nil, func() {}, err
	}

	args := append(o.args(), "--cleanup=whitespace", "-F", name)

	return g.Command(nil, args...), cleanup, nil
}
