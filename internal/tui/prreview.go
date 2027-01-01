package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/textutil"
	"github.com/yousysadmin/igit/internal/tui/overlay"
	"github.com/yousysadmin/igit/internal/tui/sidepane"
)

// PREvent is the verdict a pull-request review is submitted with.
type PREvent string

const (
	PRComment        PREvent = "COMMENT"
	PRApprove        PREvent = "APPROVE"
	PRRequestChanges PREvent = "REQUEST_CHANGES"
)

// PRPlan says how the session's annotations would be posted: anchored to diff
// lines, or folded into the review body because their line is outside the
// pull request's diff.
type PRPlan struct {
	Comments int
	InBody   int
}

// PRSubmission reports a posted review.
type PRSubmission struct {
	URL      string
	Event    PREvent
	Comments int
	InBody   int
}

// PRPartialError is a Submit that published the annotations and then failed on
// the verdict. Posting them again would duplicate them, so the retry hands over
// only what is still missing.
type PRPartialError struct {
	Submission PRSubmission // what did land
	Err        error
}

func (e *PRPartialError) Error() string { return e.Err.Error() }

func (e *PRPartialError) Unwrap() error { return e.Err }

// PRReviewer posts the session's annotations to the pull request under
// review. The composition root implements it over the forge package. nil
// means the session is not a pull-request review and quitting never asks.
type PRReviewer interface {
	Describe() string // e.g. "PR #12: title"
	Plan(ctx context.Context, annots []annot.Annotation) (PRPlan, error)
	Submit(ctx context.Context, event PREvent, annots []annot.Annotation) (PRSubmission, error)

	// Verdicts lists the events the service accepts, in menu order. The quit
	// menu offers only these.
	Verdicts() []PREvent
}

// prVerdictItems maps every verdict to its quit-menu entry, in menu order.
var prVerdictItems = []struct {
	event PREvent
	item  overlay.MenuItem
}{
	{PRComment, overlay.MenuItem{Key: 'c', Label: "Comment", ID: prMenuComment}},
	{PRApprove, overlay.MenuItem{Key: 'a', Label: "Approve", ID: prMenuApprove}},
	{PRRequestChanges, overlay.MenuItem{Key: 'r', Label: "Request changes", ID: prMenuRequestChanges}},
}

// prState drives the submit-on-quit step of a pull-request review.
type prState struct {
	reviewer   PRReviewer
	submitting bool               // a Submit is in flight, keys are ignored until it reports
	skip       bool               // the user chose to quit without posting
	result     *PRSubmission      // set once a review was posted, read by the composition root
	posted     []annot.Annotation // annotations the request already carries
	hint       string             // transient status-bar message
}

// prSubmittedMsg carries the outcome of an asynchronous Submit.
type prSubmittedMsg struct {
	sub    PRSubmission
	annots []annot.Annotation // what was handed to Submit
	err    error
}

// menu item ids of the quit menu
const (
	prMenuComment        = "pr:comment"
	prMenuApprove        = "pr:approve"
	prMenuRequestChanges = "pr:request-changes"
	prMenuSkip           = "pr:skip"
)

// PRSubmission returns the review posted during the session, or nil.
func (m Model) PRSubmission() *PRSubmission { return m.pr.result }

// PRPosted returns the annotations that went out with it. One edited or added
// afterwards is not among them.
func (m Model) PRPosted() []annot.Annotation { return m.pr.posted }

// handleQuitWithPR intercepts quit in a pull-request session that has
// annotations: instead of leaving, it opens the submit menu. Handled is false
// when there is nothing to post or the user already declined.
func (m Model) handleQuitWithPR() (Model, bool) {
	if m.pr.reviewer == nil || m.pr.skip {
		return m, false
	}

	pending := m.pendingAnnotations()
	n := len(pending)
	// the title lives in the popup border and is dropped when it does not fit,
	// so keep it short: the request name is cut, the counts stay
	name := sidepane.TruncateRight(m.pr.reviewer.Describe(), 24)
	title := name + ": nothing to post"
	switch {
	case n == 0 && len(m.pr.posted) > 0:
		title = name + ": notes posted, no verdict"
	case n > 0:
		title = fmt.Sprintf("%s: post %d %s", name, n, pluralAnnotations(n))
		if plan, err := m.pr.reviewer.Plan(context.Background(), pending); err == nil && plan.InBody > 0 {
			title += fmt.Sprintf(" (%d in the body)", plan.InBody)
		}
	}

	offered := m.pr.reviewer.Verdicts()
	items := make([]overlay.MenuItem, 0, len(prVerdictItems)+1)
	for _, v := range prVerdictItems {
		if !slices.Contains(offered, v.event) {
			continue
		}

		// a review that found nothing still carries a verdict, but a comment
		// with neither comments nor a body is one both services reject
		if n == 0 && v.event == PRComment {
			continue
		}

		items = append(items, v.item)
	}

	skip := "Quit without posting"
	if n == 0 {
		skip = "Quit without a verdict"
	}

	items = append(items, overlay.MenuItem{Key: 's', Label: skip, ID: prMenuSkip})
	if len(items) == 1 {
		return m, false // only the way out is left, so leaving is what q means
	}

	m.overlay.OpenMenu(overlay.MenuSpec{Title: title, Items: items})

	return m, true
}

// handlePRMenuChoice acts on the quit menu: skip leaves immediately, a verdict
// posts the review off the UI goroutine and quits once it has landed.
func (m Model) handlePRMenuChoice(id string) (tea.Model, tea.Cmd) {
	var event PREvent
	switch id {
	case prMenuSkip:
		m.pr.skip = true

		return m, tea.Quit
	case prMenuComment:
		event = PRComment
	case prMenuApprove:
		event = PRApprove
	case prMenuRequestChanges:
		event = PRRequestChanges
	default:
		return m, nil
	}

	m.pr.submitting = true
	m.pr.hint = "posting review to " + m.pr.reviewer.Describe() + "…"
	reviewer, annots := m.pr.reviewer, m.pendingAnnotations()

	return m, func() tea.Msg {
		sub, err := reviewer.Submit(context.Background(), event, annots)

		return prSubmittedMsg{sub: sub, annots: annots, err: err}
	}
}

// handlePRSubmitted quits after a successful post. A failure opens the error
// popup and leaves the session open so the user can retry or quit without
// posting. When only the verdict failed the annotations count as posted.
func (m Model) handlePRSubmitted(msg prSubmittedMsg) (tea.Model, tea.Cmd) {
	m.pr.submitting = false
	m.pr.hint = ""
	if msg.err == nil {
		m.recordPosted(msg.sub, msg.annots)

		return m, tea.Quit
	}

	title := "review not posted"
	advice := "q again retries, s in the menu quits and keeps the local output."
	if partial, ok := errors.AsType[*PRPartialError](msg.err); ok {
		m.recordPosted(partial.Submission, msg.annots)
		title = "verdict not posted"
		advice = "The annotations are on the request already. q again posts the verdict alone, s in the menu quits without one."
	}

	m.overlay.OpenError(overlay.ErrorSpec{
		Title:   title,
		Summary: textutil.FirstLine(msg.err.Error()),
		Detail:  msg.err.Error() + "\n\n" + advice,
	})

	return m, nil
}

// recordPosted adds a post to what the session already put on the request.
func (m *Model) recordPosted(sub PRSubmission, annots []annot.Annotation) {
	if prev := m.pr.result; prev != nil {
		sub.URL = cmp.Or(sub.URL, prev.URL)
		sub.Comments += prev.Comments
		sub.InBody += prev.InBody
	}

	m.pr.result = &sub
	m.pr.posted = slices.Concat(m.pr.posted, annots)
}

// isPRMenuChoice reports whether a menu id belongs to the quit menu.
func isPRMenuChoice(id string) bool { return strings.HasPrefix(id, "pr:") }

// pendingAnnotations are the annotations the request does not carry yet.
func (m Model) pendingAnnotations() []annot.Annotation {
	return slices.DeleteFunc(m.Annotations(), func(a annot.Annotation) bool {
		return slices.Contains(m.pr.posted, a)
	})
}

// Annotations returns the annotations of the session in file order.
func (m Model) Annotations() []annot.Annotation {
	out := make([]annot.Annotation, 0, m.store.Count())
	for _, f := range m.store.Files() {
		out = append(out, m.store.Get(f)...)
	}

	return out
}
