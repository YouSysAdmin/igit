package tui

import (
	"context"
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/gitops"
	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/overlay"
)

// openInProgressMenu offers the ways out of an unfinished merge, rebase,
// cherry-pick, revert or bisect.
func (c *CommitModel) openInProgressMenu() {
	op := c.status.InProgress
	if !op.Active() {
		c.hint = "nothing in progress: no merge, rebase or cherry-pick to finish"

		return
	}

	items := []overlay.MenuItem{}
	if op.CanContinue() {
		items = append(items, overlay.MenuItem{Key: 'c', Label: "continue, opens the message in $EDITOR", ID: "op-continue"})
	}

	label := "abort and restore the branch"
	if op.State == gitops.StateBisecting {
		label = "reset the bisect"
	}

	items = append(items, overlay.MenuItem{Key: 'a', Label: label, ID: "op-abort"})
	c.overlay.OpenMenu(overlay.MenuSpec{Title: op.Label(), Items: items})
}

// handleInProgressMenu acts on the abort/continue menu. ok is false for others.
func (c *CommitModel) handleInProgressMenu(choice string) (tea.Cmd, bool) {
	state := c.status.InProgress.State
	switch choice {
	case "op-abort":
		return c.runOp("abort "+string(state), func(ctx context.Context) error { return c.repo.AbortOperation(ctx, state) }), true
	case "op-continue":
		cmd, err := c.repo.ContinueCmd(state)
		if err != nil {
			c.hint = err.Error()

			return nil, true
		}

		return c.runInteractive(interactive{name: "continue " + string(state), cmd: cmd, capture: captureStderr}), true
	}

	return nil, false
}

// handleSyncAction runs push, pull or fetch interactively so credential and
// ssh prompts reach the terminal. Push offers a menu when the branch has no
// upstream or when a force push may be wanted.
func (c *CommitModel) handleSyncAction(action keymap.Action) tea.Cmd {
	switch action { //nolint:exhaustive // only the sync actions reach here
	case keymap.ActionFetch:
		return c.runSync("fetch", c.repo.FetchCmd(true, true))
	case keymap.ActionPull:
		if c.status.Head.Upstream == "" {
			c.hint = "no upstream configured: set one with U on the Branches tab"

			return nil
		}

		return c.runSync("pull", c.repo.PullCmd())
	case keymap.ActionPush:
		c.openPushMenu()
	case keymap.ActionAbortOrContinue:
		c.openInProgressMenu()
	}

	return nil
}

// openPushMenu offers the push variants for the current branch.
func (c *CommitModel) openPushMenu() {
	if c.status.Head.Detached || c.status.Head.Unborn {
		c.hint = "nothing to push: check out a branch with commits first"

		return
	}

	items := []overlay.MenuItem{}
	if c.status.Head.Upstream == "" {
		items = append(items, overlay.MenuItem{Key: 'u', Label: "push and set upstream (origin/" + c.status.Head.Name + ")", ID: "push-upstream"})
	} else {
		items = append(items, overlay.MenuItem{Key: 'p', Label: "push to " + c.status.Head.Upstream, ID: "push"})
	}

	items = append(items, overlay.MenuItem{Key: 'f', Label: "force push (--force-with-lease)", ID: "push-force"})
	c.overlay.OpenMenu(overlay.MenuSpec{Title: "push " + c.status.Head.Name, Items: items})
}

// handlePushMenu acts on the push menu. ok is false for other menus.
func (c *CommitModel) handlePushMenu(choice string) (tea.Cmd, bool) {
	switch choice {
	case "push":
		return c.runSync("push", c.repo.PushCmd(gitops.PushOpts{})), true
	case "push-upstream":
		return c.runSync("push", c.repo.PushCmd(gitops.PushOpts{Remote: "origin", SetUpstream: true})), true
	case "push-force":
		remote := ""
		if c.status.Head.Upstream == "" {
			remote = "origin"
		}

		return c.runSync("force push", c.repo.PushCmd(gitops.PushOpts{Remote: remote, ForceWithLease: true})), true
	}

	return nil, false
}

// runSync runs a push, pull or fetch. It opens no editor, so both streams are
// captured.
func (c *CommitModel) runSync(name string, cmd *exec.Cmd) tea.Cmd {
	return c.runInteractive(interactive{name: name, cmd: cmd, capture: captureAll})
}
