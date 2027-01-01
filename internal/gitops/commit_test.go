package gitops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// commit runs CommitFileCmd to its end, the error carries the command output.
func commit(t *testing.T, g *Git, msg string, o CommitOpts) error {
	t.Helper()
	cmd, cleanup, err := g.CommitFileCmd(o, msg)
	require.NoError(t, err)
	defer cleanup()
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}

	return nil
}

func TestCommit_e2e(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	ctx := t.Context()

	has, err := g.HasStagedChanges(ctx)
	require.NoError(t, err)
	assert.False(t, has)

	writeRepoFile(t, dir, "a.txt", "one\nTWO\nthree\n")
	require.NoError(t, g.StageFiles(ctx, []string{"a.txt"}))
	has, err = g.HasStagedChanges(ctx)
	require.NoError(t, err)
	assert.True(t, has)

	msg := "feat: change two\n\nBody line with ünïcode\n\n## not a header\n"
	require.NoError(t, commit(t, g, msg, CommitOpts{}))
	last, err := g.LastCommitMessage(ctx)
	require.NoError(t, err)
	assert.Equal(t, "feat: change two\n\nBody line with ünïcode\n\n## not a header", last, "--cleanup=whitespace keeps # lines")

	// amend without editing keeps the message
	writeRepoFile(t, dir, "b.txt", "b\n")
	require.NoError(t, g.StageFiles(ctx, []string{"b.txt"}))
	gitRun(t, dir, "commit", "-q", "--amend", "--no-edit")
	assert.Equal(t, "1", strings.TrimSpace(gitOut(t, dir, "rev-list", "--count", "HEAD^..HEAD")))
	assert.Contains(t, gitOut(t, dir, "show", "--stat", "--format=", "HEAD"), "b.txt")
	last, err = g.LastCommitMessage(ctx)
	require.NoError(t, err)
	assert.Equal(t, "feat: change two\n\nBody line with ünïcode\n\n## not a header", last)

	// nothing staged
	require.Error(t, commit(t, g, "signed", CommitOpts{}))
	writeRepoFile(t, dir, "b.txt", "bb\n")
	require.NoError(t, g.StageFiles(ctx, []string{"b.txt"}))
	require.NoError(t, commit(t, g, "signed", CommitOpts{Signoff: true}))
	last, err = g.LastCommitMessage(ctx)
	require.NoError(t, err)
	assert.Contains(t, last, "Signed-off-by: Test <test@example.com>")

	msgs, err := g.CommitMessages(ctx, 10)
	require.NoError(t, err)
	require.Len(t, msgs, 3)
	assert.Contains(t, msgs[0], "signed")
	assert.Equal(t, "feat: change two\n\nBody line with ünïcode\n\n## not a header", msgs[1])
	assert.Equal(t, "init", msgs[2])
	msgs, err = g.CommitMessages(ctx, 0)
	require.NoError(t, err)
	assert.Nil(t, msgs)
}

func TestCommit_hooksAndNoVerify_e2e(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	ctx := t.Context()
	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700)) //nolint:gosec // hook must be executable
	writeRepoFile(t, dir, "a.txt", "changed\n")
	require.NoError(t, g.StageFiles(ctx, []string{"a.txt"}))
	err := commit(t, g, "blocked", CommitOpts{})
	require.Error(t, err, "pre-commit hook rejects")
	require.NoError(t, commit(t, g, "forced", CommitOpts{NoVerify: true}))
}

func TestCommit_hookOutputAndEnvironment_e2e(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	ctx := t.Context()
	// the hook reports on stdout like most hook runners do, and lists the
	// staged files through a glob pathspec, which an inherited literal
	// setting would turn into no match at all
	script := "#!/bin/sh\necho 'lint: trailing whitespace in a.txt'\n" +
		"echo \"staged: [$(git diff --cached --name-only -- '*.txt')]\"\nexit 1\n"
	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	require.NoError(t, os.WriteFile(hook, []byte(script), 0o700)) //nolint:gosec // hook must be executable
	writeRepoFile(t, dir, "a.txt", "changed\n")
	require.NoError(t, g.StageFiles(ctx, []string{"a.txt"}))
	err := commit(t, g, "blocked", CommitOpts{})
	require.ErrorContains(t, err, "lint: trailing whitespace in a.txt", "hook stdout reaches the error")
	require.ErrorContains(t, err, "staged: [a.txt]", "hook sees git's default pathspec handling")
}

func TestCommitEditorCmd(t *testing.T) {
	g := New(t.TempDir())
	cmd, cleanup, err := g.CommitEditorCmd(CommitOpts{Amend: true, NoVerify: true}, "")
	require.NoError(t, err)
	cleanup()
	assert.Equal(t, []string{"git", "commit", "--amend", "--no-verify"}, cmd.Args)
	assert.Equal(t, g.WorkDir(), cmd.Dir)
	assert.NotContains(t, cmd.Env, "GIT_TERMINAL_PROMPT=0", "the editor commit is interactive")

	cmd, cleanup, err = g.CommitEditorCmd(CommitOpts{}, "seed subject\n\nbody\n")
	require.NoError(t, err)
	require.Len(t, cmd.Args, 4)
	assert.Equal(t, "--edit", cmd.Args[2])
	file := strings.TrimPrefix(cmd.Args[3], "--file=")
	data, err := os.ReadFile(file) //nolint:gosec // temp file created by the code under test
	require.NoError(t, err)
	assert.Equal(t, "seed subject\n\nbody\n", string(data))
	cleanup()
	assert.NoFileExists(t, file)
	cleanup() // idempotent
}

func TestCommit_unbornBranch_e2e(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.email", "t@e.com")
	gitRun(t, dir, "config", "user.name", "T")
	g := New(dir)
	ctx := t.Context()

	last, err := g.LastCommitMessage(ctx)
	require.NoError(t, err)
	assert.Empty(t, last)
	msgs, err := g.CommitMessages(ctx, 5)
	require.NoError(t, err)
	assert.Empty(t, msgs)
	has, err := g.HasStagedChanges(ctx)
	require.NoError(t, err)
	assert.False(t, has)

	writeRepoFile(t, dir, "a.txt", "a\n")
	require.NoError(t, g.StageFiles(ctx, []string{"a.txt"}))
	has, err = g.HasStagedChanges(ctx)
	require.NoError(t, err)
	assert.True(t, has, "an unborn branch counts index entries as staged")
	require.NoError(t, commit(t, g, "first", CommitOpts{}))
	last, err = g.LastCommitMessage(ctx)
	require.NoError(t, err)
	assert.Equal(t, "first", last)
}

func TestCommitOpts_args(t *testing.T) {
	assert.Equal(t, []string{"commit"}, CommitOpts{}.args())
	assert.Equal(t, []string{"commit", "--amend", "--no-edit", "--no-verify", "--signoff"},
		CommitOpts{Amend: true, NoEdit: true, NoVerify: true, Signoff: true}.args())
}

func TestLogReaders_ignoreSignatures(t *testing.T) {
	g := setupRepo(t)
	dir := g.WorkDir()
	// a gpg that signs anything and is talkative when it verifies
	gpg := filepath.Join(dir, ".git", "gpg")
	script := "#!/bin/sh\ncat >/dev/null\ncase \"$*\" in\n*--verify*) echo 'gpg: Good signature' >&2 ;;\n" +
		"*) echo '[GNUPG:] SIG_CREATED ' >&2; printf -- '-----BEGIN PGP SIGNATURE-----\\nx\\n-----END PGP SIGNATURE-----\\n' ;;\nesac\n"
	require.NoError(t, os.WriteFile(gpg, []byte(script), 0o700)) //nolint:gosec // must be executable
	gitRun(t, dir, "config", "gpg.program", gpg)
	gitRun(t, dir, "config", "log.showSignature", "true")
	writeRepoFile(t, dir, "a.txt", "signed\n")
	gitRun(t, dir, "commit", "-q", "-a", "-S", "-m", "signed")
	require.Contains(t, gitOut(t, dir, "log", "-1"), "gpg: Good signature")

	last, err := g.LastCommitMessage(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "signed", last)
	messages, err := g.CommitMessages(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"signed"}, messages)
	commits, err := g.Log(t.Context(), "", 1)
	require.NoError(t, err)
	require.Len(t, commits, 1)
	assert.Len(t, commits[0].Hash, 40)
	files, err := g.CommitFiles(t.Context(), "HEAD")
	require.NoError(t, err)
	assert.Len(t, files, 1)
}
