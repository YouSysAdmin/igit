package forge

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/textutil"
)

// Runner executes an external command in dir with stdin and returns its
// stdout. The default runs the process. tests inject a fake.
type Runner func(ctx context.Context, dir, name, stdin string, args ...string) (string, error)

// CommandError is a failed gh or glab invocation with its stderr.
type CommandError struct {
	Name   string
	Args   []string
	Stderr string
	Err    error
}

func (e *CommandError) Error() string {
	// the service words the message, so it is as untrusted as a comment
	msg := textutil.FirstLine(normalizeBody(e.Stderr))
	if msg == "" {
		msg = e.Err.Error()
	}

	return e.Name + " " + strings.Join(e.Args, " ") + ": " + msg
}

func (e *CommandError) Unwrap() error { return e.Err }

// execRunner runs the process. git goes through the shared runner, so the
// environment is the one every other git command of igit gets.
func execRunner(ctx context.Context, dir, name, stdin string, args ...string) (string, error) {
	if name == "git" {
		opts := git.RunOpts{Stdin: strings.NewReader(stdin)}
		if _, set := os.LookupEnv(terminalPromptEnv); !set && len(args) > 0 && args[0] == "fetch" {
			// nothing is on screen yet, so git may still ask for credentials
			opts.ExtraEnv = []string{terminalPromptEnv + "=1"}
		}

		out, err := git.NewRunner(dir).Run(ctx, opts, args...)
		if err != nil {
			return "", fmt.Errorf("run git: %w", err)
		}

		return out, nil
	}

	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // args are built from parsed request data, never from free text
	cmd.Dir = dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", &CommandError{Name: name, Args: args, Stderr: stderr.String(), Err: err}
	}

	return stdout.String(), nil
}

const terminalPromptEnv = "GIT_TERMINAL_PROMPT"

// decode reads the JSON a CLI printed. Blank output is the zero value, gh and
// glab print nothing for an empty list. what names the payload in the error.
func decode[T any](out, what string) (T, error) {
	var v T
	if strings.TrimSpace(out) == "" {
		return v, nil
	}

	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return v, fmt.Errorf("parse %s: %w", what, err)
	}

	return v, nil
}
