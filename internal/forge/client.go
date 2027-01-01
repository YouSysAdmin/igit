// Package forge connects a review session to the code-hosting service that
// owns the request: resolving it, fetching its commits into the local clone
// and posting the session's annotations as a review. GitHub goes through the
// gh CLI and GitLab through glab, both supply authentication. git handles
// everything that touches the repository.
package forge

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
)

// Kind names the hosting service behind a request.
type Kind string

const (
	KindGitHub Kind = "github"
	KindGitLab Kind = "gitlab"
)

// Client is what a hosting service offers a review session: resolve the
// request, fetch its commits, anchor annotations to its diff and post them.
// The composition root picks one with Open, the TUI sees it through an adapter.
type Client interface {
	Available() error
	Resolve(ctx context.Context, ref string) (PullRequest, error)
	Prepare(ctx context.Context, pr *PullRequest) error
	Plan(ctx context.Context, pr PullRequest, annots []annot.Annotation) (Plan, error)
	Submit(ctx context.Context, pr PullRequest, event Event, annots []annot.Annotation) (Submission, error)
	Comments(ctx context.Context, pr PullRequest) ([]LineComment, error)
	ListOpen(ctx context.Context) ([]Summary, error)

	// Since resolves what an incremental review starts from and makes the
	// commit readable in the clone. rev is a revision, or empty to ask the
	// service for the commit the current user last reviewed. A zero Baseline
	// with a nil error means there is no such review.
	Since(ctx context.Context, pr PullRequest, rev string) (Baseline, error)

	// Kind names the service.
	Kind() Kind

	// Verdicts lists the events the service accepts, the quit menu offers them.
	Verdicts() []Event

	// IsNoRequest reports whether err says the checked-out branch has no
	// request, the cue to offer the open ones instead.
	IsNoRequest(err error) bool
}

// PullRequest identifies a pull or merge request and the commits its review
// compares: the merge base of the head with the base branch, and the head.
type PullRequest struct {
	Forge     Kind
	Host      string // GitHub host, github.com or an Enterprise one
	Owner     string // GitHub owner
	Repo      string // GitHub repository
	Project   string // GitLab project path, groups included
	Number    int
	URL       string
	Title     string
	BaseRef   string // base branch name
	HeadRef   string // head branch name
	HeadSHA   string
	BaseSHA   string // GitLab diff_refs.base_sha, the merge base the service computed
	StartSHA  string // GitLab diff_refs.start_sha, the base branch commit
	Remote    string // local remote the request was fetched from, set by Prepare
	MergeBase string // merge base of HeadSHA and the base branch, set by Prepare

	// ReviewBase is the commit an incremental review starts from, empty when the
	// session shows the whole request. Annotations on removed lines carry its
	// line numbers, which are not the ones the service anchors to.
	ReviewBase string
}

// Ref is the two-ref range the review renders: merge base .. head.
func (pr PullRequest) Ref() string { return pr.MergeBase + ".." + pr.HeadSHA }

// Name is the short reference of the request: "PR #12" or "MR !12".
func (pr PullRequest) Name() string {
	if pr.Forge == KindGitLab {
		return fmt.Sprintf("MR !%d", pr.Number)
	}

	return fmt.Sprintf("PR #%d", pr.Number)
}

// Label names the request for headers: "PR #12: title".
func (pr PullRequest) Label() string {
	if pr.Title == "" {
		return pr.Name()
	}

	return pr.Name() + ": " + pr.Title
}

// Noun is how the service calls a request: "pull request" or "merge request".
func (pr PullRequest) Noun() string { return KindNoun(pr.Forge) }

// KindNoun is the request noun of a service.
func KindNoun(k Kind) string {
	if k == KindGitLab {
		return "merge request"
	}

	return "pull request"
}

// requestName is the request in the middle of a sentence: "pull request #12"
// or "merge request !12".
func (pr PullRequest) requestName() string {
	sigil := "#"
	if pr.Forge == KindGitLab {
		sigil = "!"
	}

	return fmt.Sprintf("%s %s%d", pr.Noun(), sigil, pr.Number)
}

// ScopeKind is the history scope prefix: "pr" or "mr".
func (pr PullRequest) ScopeKind() string {
	if pr.Forge == KindGitLab {
		return "mr"
	}

	return "pr"
}

// Baseline is what an incremental review starts from and how it sits under the
// head, which decides how much of the range is the author's own work.
type Baseline struct {
	Commit    string // full hash, empty when there is no earlier review to start from
	Rewritten bool   // the head does not descend from Commit, the branch was rewritten
	Merged    bool   // the base branch was merged in since Commit
}

// baselineFor resolves rev to a commit the clone can read and reports how it
// sits under the request head.
func baselineFor(ctx context.Context, run Runner, dir string, pr PullRequest, rev string) (Baseline, error) {
	sha, err := ensureCommit(ctx, run, dir, pr.Remote, rev)
	if err != nil {
		return Baseline{}, err
	}

	b := Baseline{Commit: sha}
	if _, aerr := run(ctx, dir, "git", "", "merge-base", "--is-ancestor", sha, pr.HeadSHA); aerr != nil {
		b.Rewritten = true
	}

	if pr.Remote != "" && pr.BaseRef != "" && pr.MergeBase != "" {
		if out, berr := run(ctx, dir, "git", "", "merge-base", pr.Remote+"/"+pr.BaseRef, sha); berr == nil {
			b.Merged = strings.TrimSpace(out) != pr.MergeBase
		}
	}

	return b, nil
}

// Event is a review verdict. GitHub takes all three, GitLab maps them to
// publishing the notes, approving and requesting changes.
type Event string

const (
	EventComment        Event = "COMMENT"
	EventApprove        Event = "APPROVE"
	EventRequestChanges Event = "REQUEST_CHANGES"
)

// Comment is one anchored review comment in the GitHub API shape: a line (or
// line range) on one side of the diff. GitLab derives its position from it.
type Comment struct {
	Path      string `json:"path"`
	Body      string `json:"body"`
	Line      int    `json:"line,omitzero"`
	Side      string `json:"side,omitempty"`
	StartLine int    `json:"start_line,omitzero"`
	StartSide string `json:"start_side,omitempty"`
}

// Plan is what a set of annotations becomes: comments the service can anchor
// to a diff line, and annotations it cannot anchor (whole-file notes, lines
// outside the request's diff), which go into the review body as text because
// the APIs reject them as comments.
type Plan struct {
	Comments []Comment
	Outside  []annot.Annotation
}

// Submission reports a posted review.
type Submission struct {
	URL      string
	Event    Event
	Comments int // anchored comments
	InBody   int // annotations folded into the review body
}

// PartialError reports a review whose notes are published while its verdict is
// not. Posting the same annotations again would duplicate them, so a retry
// submits the verdict alone.
type PartialError struct {
	Submission Submission // what did land, with the comment event
	Err        error
}

func (e *PartialError) Error() string {
	return e.Err.Error() + " (notes are published, the verdict is not)"
}

func (e *PartialError) Unwrap() error { return e.Err }

// bodyFor renders the annotations that cannot be anchored as a list in the
// review body, keeping their file (and line) so they stay actionable.
func bodyFor(outside []annot.Annotation) string {
	if len(outside) == 0 {
		return ""
	}

	sorted := slices.Clone(outside)
	slices.SortStableFunc(sorted, func(a, b annot.Annotation) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
	})
	var b strings.Builder
	b.WriteString("Notes that do not map to a diff line:\n")
	for _, a := range sorted {
		loc := fmt.Sprintf("%s:%d", a.File, a.Line)
		switch {
		case a.Line == 0:
			loc = a.File
		case a.EndLine > a.Line:
			loc = fmt.Sprintf("%s:%d-%d", a.File, a.Line, a.EndLine)
		}

		fmt.Fprintf(&b, "\n- `%s`: %s", loc, strings.TrimSpace(a.Comment))
	}

	return b.String()
}

// LineComment is an existing review comment. Line is 0 when the service
// anchors it to the file rather than to a line, or when the line it was
// written against is gone from the current diff. The Orig fields say where it
// was written, which is all a reader has left once that happens.
type LineComment struct {
	Path     string
	Line     int    // line on Side, the end of the range for multi-line comments
	Side     string // LEFT or RIGHT
	Author   string
	Body     string
	Outdated bool   // the request moved past the revision the comment was written on
	OrigPath string // path it was written against, empty when it is Path
	OrigLine int    // line it was written against, 0 when unknown
	OrigSHA  string // commit it was written against, empty when unknown
}

// Summary is one entry of the open pull request list.
type Summary struct {
	Number int
	Title  string
	Author string
	Branch string
	Draft  bool
}

// newSummary builds a list entry from what the service sent.
func newSummary(number int, title, author, branch string, draft bool) Summary {
	return Summary{
		Number: number, Title: normalizeLine(title), Author: normalizeLine(author),
		Branch: normalizeLine(branch), Draft: draft,
	}
}

// allVerdicts is the full set of events, in menu order.
var allVerdicts = []Event{EventComment, EventApprove, EventRequestChanges}

// normalizeBody makes comment text safe to draw: the services return CRLF line
// endings, and a bare carriage return sent to a terminal returns the cursor to
// the start of the line, which overwrites whatever was drawn there. Anyone can
// write a comment, so escape sequences and other control bytes go too.
func normalizeBody(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	return strings.TrimSpace(git.SanitizeCommitText(s))
}

// normalizeLine is normalizeBody for values shown on one line: titles, user
// names, branches and the messages of the service.
func normalizeLine(s string) string {
	return strings.Join(strings.Fields(normalizeBody(s)), " ")
}
