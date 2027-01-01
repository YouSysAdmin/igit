package gitops

import "os/exec"

// PushOpts tunes `git push`.
type PushOpts struct {
	Remote         string // "" = the configured upstream remote
	SetUpstream    bool   // --set-upstream
	ForceWithLease bool   // --force-with-lease
}

// PushCmd builds an interactive push so credential and ssh prompts reach the
// terminal. The caller runs it through tea.ExecProcess.
func (g *Git) PushCmd(o PushOpts) *exec.Cmd {
	args := []string{"push"}
	if o.ForceWithLease {
		args = append(args, "--force-with-lease")
	}

	if o.SetUpstream {
		args = append(args, "--set-upstream")
	}

	if o.Remote != "" {
		args = append(args, o.Remote, "HEAD")
	}

	return g.Command(nil, args...)
}

// PullCmd builds an interactive pull. GIT_SEQUENCE_EDITOR is disabled so a
// rebase pull never opens an editor.
func (g *Git) PullCmd() *exec.Cmd {
	return g.Command([]string{"GIT_SEQUENCE_EDITOR=:"}, "pull", "--no-edit")
}

// FetchCmd builds an interactive fetch.
func (g *Git) FetchCmd(all, prune bool) *exec.Cmd {
	args := []string{"fetch", "--no-write-fetch-head"}
	if all {
		args = append(args, "--all")
	}

	if prune {
		args = append(args, "--prune")
	}

	return g.Command(nil, args...)
}
