package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/yousysadmin/igit/internal/textutil"
)

// literalPathspecs makes git treat every path argument as a literal filename.
// Without it a tracked file whose name begins with ":(" or contains a glob
// character is parsed as a pathspec expression and selects a different file,
// or no file at all.
const literalPathspecs = "GIT_LITERAL_PATHSPECS=1"

// conflictingPathspecEnv lists the global pathspec settings git refuses to combine
// with literal mode: with either of them set truthy in the environment every
// command dies with "global 'literal' pathspec setting is incompatible with all
// other global pathspec settings". GIT_NOGLOB_PATHSPECS is absent on purpose,
// git accepts it alongside literal mode.
var conflictingPathspecEnv = []string{"GIT_GLOB_PATHSPECS=", "GIT_ICASE_PATHSPECS="}

// waitDelay is how long a finished git may keep its output pipes open. A process
// a hook left in the background inherits them, and waiting for it would block
// the caller for as long as it lives.
const waitDelay = time.Second

// A write that found the index locked is tried again this often. igit's own
// background diffs refresh the index and hold the lock for an instant.
const (
	lockRetries    = 10
	lockRetryDelay = 30 * time.Millisecond
)

// GitEnv returns the environment for a child git process: the current environment
// with literal pathspec handling forced on and the settings that conflict with it
// removed. Paths reach git straight from the file listing or from the user, so a
// file actually named ":(top)x" or "*.go" must select itself rather than be parsed
// as a pathspec expression. Nothing here relies on pathspec magic. Dropping the
// conflicting entries is harmless, since neither affects a literal path.
func GitEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if slices.ContainsFunc(conflictingPathspecEnv, func(p string) bool { return strings.HasPrefix(kv, p) }) {
			continue
		}

		out = append(out, kv)
	}

	return append(out, literalPathspecs)
}

// Runner executes git inside one working tree. Both the read layer in this
// package and the write layer in internal/gitops go through it, so the
// environment and the error shape are the same in review and commit mode.
type Runner struct {
	workDir string
}

// NewRunner returns a Runner bound to workDir (the repository root or any
// directory inside it).
func NewRunner(workDir string) *Runner { return &Runner{workDir: workDir} }

// WorkDir returns the directory commands run in.
func (r *Runner) WorkDir() string { return r.workDir }

// RunOpts tunes one non-interactive invocation.
type RunOpts struct {
	Stdin       io.Reader // fed to the process, e.g. a patch or a commit message
	ExtraEnv    []string  // appended to the standard environment
	Background  bool      // sets GIT_OPTIONAL_LOCKS=0 for polling reads that must not block on index.lock
	OkExitCodes []int     // exit codes that are not failures (e.g. 1 for `diff --quiet`)

	// GlobPathspecs keeps git's default pathspec magic instead of forcing
	// GIT_LITERAL_PATHSPECS=1. `git stash push` runs sub-commands with its own
	// pathspecs internally and silently drops untracked files under the
	// literal setting, and hooks inherit the variable, so commands that take
	// no path arguments but run hooks (checkout, merge, rebase) must not set
	// it either.
	GlobPathspecs bool

	// RetryLocked repeats a command that failed because another git held the
	// index lock. Only for commands that take the lock before changing anything.
	RetryLocked bool
}

// Run executes git with the standard environment, capturing stdout and stderr
// separately. A non-zero exit that is not in OkExitCodes becomes an *Error.
// Messages come in English whatever the user's locale, callers match on them.
func (r *Runner) Run(ctx context.Context, o RunOpts, args ...string) (string, error) {
	out, err := r.run(ctx, o, args)
	for range lockRetries {
		if !o.RetryLocked || !indexLocked(err) {
			break
		}

		if seeker, ok := o.Stdin.(io.Seeker); ok {
			if _, seekErr := seeker.Seek(0, io.SeekStart); seekErr != nil {
				break
			}
		}

		time.Sleep(lockRetryDelay)
		out, err = r.run(ctx, o, args)
	}

	return out, err
}

// indexLocked reports whether err is git failing to take the index lock.
func indexLocked(err error) bool {
	gitErr, ok := errors.AsType[*Error](err)

	return ok && strings.Contains(gitErr.Stderr, "index.lock': File exists")
}

func (r *Runner) run(ctx context.Context, o RunOpts, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // args are constructed internally, never from user text
	cmd.Dir = r.workDir
	cmd.Env = r.env(o.Background, o.ExtraEnv, true)
	cmd.WaitDelay = waitDelay
	if o.GlobPathspecs {
		cmd.Env = withoutLiteralPathspecs(cmd.Env)
	}

	cmd.Stdin = o.Stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := IgnoreWaitDelay(cmd.Run())
	if err == nil {
		return stdout.String(), nil
	}

	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		code := exitErr.ExitCode()
		if slices.Contains(o.OkExitCodes, code) {
			return stdout.String(), nil
		}

		return "", &Error{Args: args, Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code, Err: err}
	}

	return "", &Error{Args: args, Stderr: stderr.String(), ExitCode: -1, Err: err}
}

// IgnoreWaitDelay turns exec.ErrWaitDelay into success. It is what Wait returns
// for a git that exited with zero while a process it started still held its
// output, which says nothing about git's own work.
func IgnoreWaitDelay(err error) error {
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}

	return err
}

// Command returns an interactive git command bound to the working tree, for
// operations that must own the terminal (editor commits, push/pull with
// credential prompts). GIT_TERMINAL_PROMPT stays enabled. Interactive
// commands take no path arguments, and the editor, the hooks and the remote
// helpers they spawn must see the user's own pathspec settings, so the
// literal-pathspec variable is left out. The caller runs it through
// tea.ExecProcess and passes the result through IgnoreWaitDelay.
func (r *Runner) Command(extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), "git", args...) //nolint:gosec // args are constructed internally, never from user text
	cmd.Dir = r.workDir
	cmd.Env = withoutLiteralPathspecs(r.env(false, extraEnv, false))
	cmd.WaitDelay = waitDelay

	return cmd
}

// withoutLiteralPathspecs drops the literal-pathspec setting from env.
func withoutLiteralPathspecs(env []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "GIT_LITERAL_PATHSPECS=") })
}

// env builds the process environment: the literal-pathspec environment plus,
// for non-interactive runs, GIT_TERMINAL_PROMPT=0 and English messages, and
// GIT_OPTIONAL_LOCKS=0 for background polling.
func (r *Runner) env(background bool, extra []string, noPrompt bool) []string {
	env := GitEnv()
	if noPrompt {
		env = append(englishMessages(env), "GIT_TERMINAL_PROMPT=0")
	}

	if background {
		env = append(env, "GIT_OPTIONAL_LOCKS=0")
	}

	return append(env, extra...)
}

// englishMessages switches the message language to English and keeps the other
// locale categories. LC_ALL overrides every category, so its value moves to
// LC_CTYPE, the one that decides how git reads non-ASCII text.
func englishMessages(env []string) []string {
	out := make([]string, 0, len(env)+2)
	ctype := ""
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch name {
		case "LC_ALL":
			ctype = value
		case "LC_MESSAGES", "LANGUAGE":
		default:
			out = append(out, kv)
		}
	}

	if ctype != "" {
		out = append(out, "LC_CTYPE="+ctype)
	}

	return append(out, "LC_MESSAGES=C")
}

// Error is a failed git invocation. Error() is short enough for a status
// line. Detail() carries the full stderr for a popup.
type Error struct {
	Args     []string
	Stdout   string
	Stderr   string
	ExitCode int
	Err      error
}

// Error returns "git <args>: <reason>".
func (e *Error) Error() string {
	msg := e.reason()
	if msg == "" && e.Err != nil {
		msg = e.Err.Error()
	}

	if msg == "" {
		msg = fmt.Sprintf("exit status %d", e.ExitCode)
	}

	return e.commandLine() + ": " + msg
}

// reason picks the line that says what went wrong: the fatal or error line of
// stderr, otherwise its first line. A conflicted merge or stash pop explains
// itself on stdout, and the last line there is the summary.
func (e *Error) reason() string {
	for line := range strings.Lines(e.Stderr) {
		if strings.HasPrefix(line, "fatal: ") || strings.HasPrefix(line, "error: ") {
			return strings.TrimSpace(line)
		}
	}

	if msg := textutil.FirstLine(e.Stderr); msg != "" {
		return msg
	}

	out := strings.TrimSpace(e.Stdout)

	return strings.TrimSpace(out[strings.LastIndexByte(out, '\n')+1:])
}

// commandLine returns the command as a user would type it, without the
// configuration overrides in front of the subcommand.
func (e *Error) commandLine() string {
	args := e.Args
	for len(args) > 2 && args[0] == "-c" {
		args = args[2:]
	}

	return "git " + strings.Join(args, " ")
}

// Unwrap exposes the underlying exec error.
func (e *Error) Unwrap() error { return e.Err }

// Detail returns the command line followed by everything git printed.
func (e *Error) Detail() string {
	var b strings.Builder
	b.WriteString("$ " + e.commandLine() + "\n")
	if s := strings.Trim(strings.TrimRight(e.Stdout, "\n")+"\n"+strings.TrimRight(e.Stderr, "\n"), "\n"); s != "" {
		b.WriteString(s)
	} else if e.Err != nil {
		b.WriteString(e.Err.Error())
	}

	return b.String()
}
