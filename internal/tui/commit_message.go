package tui

import (
	"context"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/gitops"
	"github.com/yousysadmin/igit/internal/textutil"
	"github.com/yousysadmin/igit/internal/tui/overlay"
)

// commitHistoryLen is how many recent commit messages the prompt offers.
const commitHistoryLen = 20

// commitPromptMsg carries what the commit prompt needs: whether anything is
// staged, the message history and, for an amend, HEAD's message.
type commitPromptMsg struct {
	amend     bool
	hasStaged bool
	history   []string
	last      string
	err       error
}

// commitDraft is a message typed in the prompt whose commit has not gone
// through. A rejected commit (a failing hook, say) leaves it here and the next
// prompt starts from it. amend tells which of the two prompts it belongs to. An
// amend message describes one commit, so it is only offered while head is HEAD.
type commitDraft struct {
	amend bool
	head  string
	text  string
}

// prepareCommitPrompt gathers prompt data off the UI goroutine. The prompt
// opens when commitPromptMsg arrives.
func (c *CommitModel) prepareCommitPrompt(amend bool) tea.Cmd {
	repo := c.repo

	return func() tea.Msg {
		ctx := context.Background()
		has, err := repo.HasStagedChanges(ctx)
		if err != nil {
			return commitPromptMsg{amend: amend, err: err}
		}

		history, err := repo.CommitMessages(ctx, commitHistoryLen)
		if err != nil {
			return commitPromptMsg{amend: amend, err: err}
		}

		msg := commitPromptMsg{amend: amend, hasStaged: has, history: history}
		if amend {
			msg.last, err = repo.LastCommitMessage(ctx)
			if err != nil {
				return commitPromptMsg{amend: amend, err: err}
			}
		}

		return msg
	}
}

func (c *CommitModel) handleCommitPrompt(msg commitPromptMsg) tea.Cmd {
	if msg.err != nil {
		c.showError("commit", msg.err)

		return nil
	}

	if !msg.amend && !msg.hasStaged {
		c.hint = "nothing staged: stage changes first"

		return nil
	}

	spec := overlay.PromptSpec{
		ID:          "commit",
		Title:       "commit message",
		Placeholder: "summary",
		History:     msg.history,
		Editor:      "edit full message in $EDITOR",
	}
	if msg.amend {
		spec.ID = "amend-edit"
		spec.Title = "amend: new message"
		last := msg.last
		if c.draft.amend && c.draft.head == c.status.Head.OID {
			last = c.draft.text
		}

		spec.Initial = textutil.FirstLine(last)
		c.pending = pendingAction{id: "amend-edit", seed: last}
	} else if !c.draft.amend {
		spec.Initial = textutil.FirstLine(c.draft.text)
	}

	c.overlay.OpenPrompt(spec)

	return nil
}

// commitOpts returns the configured commit options, with amend when asked.
func (c *CommitModel) commitOpts(amend bool) gitops.CommitOpts {
	return gitops.CommitOpts{Amend: amend, NoVerify: c.noVerify, Signoff: c.signoff}
}

// handlePromptSubmitted records the commit typed into the prompt.
func (c *CommitModel) handlePromptSubmitted(id, value string) tea.Cmd {
	msg := strings.TrimSpace(value)
	p := c.pending
	c.pending = pendingAction{}
	if cmd, ok := c.handleHistoryPrompt(id, value, p); ok {
		return cmd
	}

	switch id {
	case "commit":
		return c.commitWith(msg, c.commitOpts(false))
	case "amend-edit":
		// the prompt edits the subject only. Keep the previous body when the
		// subject changed but a body existed
		if body := bodyOf(p.seed); body != "" {
			msg += "\n\n" + body
		}

		return c.commitWith(msg, c.commitOpts(true))
	}

	return nil
}

func bodyOf(s string) string {
	_, rest, found := strings.Cut(s, "\n")
	if !found {
		return ""
	}

	return strings.TrimSpace(rest)
}

// handlePromptEditor continues a prompt in $EDITOR: the typed text seeds the
// editor buffer of an interactive git commit.
func (c *CommitModel) handlePromptEditor(id, value string) tea.Cmd {
	p := c.pending
	c.pending = pendingAction{}
	seed := value
	if id == "amend-edit" {
		if body := bodyOf(p.seed); body != "" {
			seed = value + "\n\n" + body
		}

		return c.commitInEditorWith(c.commitOpts(true), seed)
	}

	return c.commitInEditor(seed)
}

// commitWith runs the commit with the terminal attached, so hook output shows
// while it runs and a GPG passphrase prompt can reach the user. An empty msg
// with NoEdit keeps HEAD's message without opening an editor.
func (c *CommitModel) commitWith(msg string, opts gitops.CommitOpts) tea.Cmd {
	name := commitOpName(opts)
	var cmd *exec.Cmd
	var cleanup func()
	var err error
	if msg != "" {
		c.draft = commitDraft{amend: opts.Amend, head: c.status.Head.OID, text: msg}
		cmd, cleanup, err = c.repo.CommitFileCmd(opts, msg)
	} else {
		cmd, cleanup, err = c.repo.CommitEditorCmd(opts, "")
	}

	if err != nil {
		c.hint = name + ": " + err.Error()

		return nil
	}

	return c.runInteractive(interactive{name: name, cmd: cmd, capture: captureStderr, cleanup: cleanup})
}

// commitOpName names a commit for the status bar and the error popup.
func commitOpName(opts gitops.CommitOpts) string {
	if opts.Amend {
		return opAmend
	}

	return opCommit
}

// commitInEditor opens an interactive git commit whose message editor is
// seeded with seed (empty = git's default template).
func (c *CommitModel) commitInEditor(seed string) tea.Cmd {
	return c.commitInEditorWith(c.commitOpts(false), seed)
}

func (c *CommitModel) commitInEditorWith(opts gitops.CommitOpts, seed string) tea.Cmd {
	if seed != "" {
		c.draft = commitDraft{amend: opts.Amend, head: c.status.Head.OID, text: seed}
	}

	name := commitOpName(opts)
	cmd, cleanup, err := c.repo.CommitEditorCmd(opts, seed)
	if err != nil {
		c.hint = name + ": " + err.Error()

		return nil
	}

	return c.runInteractive(interactive{name: name, cmd: cmd, capture: captureStderr, cleanup: cleanup})
}

// openAmendMenu offers the two amend flavors.
func (c *CommitModel) openAmendMenu() {
	if c.status.Head.Unborn {
		c.hint = "nothing to amend: no commits yet"

		return
	}

	c.overlay.OpenMenu(overlay.MenuSpec{Title: "amend HEAD", Items: []overlay.MenuItem{
		{Key: 'k', Label: "amend with staged changes, keep message", ID: "amend-keep"},
		{Key: 'e', Label: "amend and edit the message", ID: "amend-edit"},
	}})
}
