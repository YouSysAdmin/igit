package forge

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/yousysadmin/igit/internal/annot"
)

// Review is the POST /pulls/{n}/reviews payload.
type Review struct {
	CommitID string    `json:"commit_id"`
	Body     string    `json:"body,omitempty"`
	Event    string    `json:"event"`
	Comments []Comment `json:"comments,omitempty"`
}

// GitHub reviews pull requests of the repository cloned at dir.
type GitHub struct {
	dir string
	run Runner
}

// NewWithRunner returns a client whose commands go through run.
func NewWithRunner(dir string, run Runner) *GitHub { return &GitHub{dir: dir, run: run} }

// Available reports whether the gh CLI can be found.
func (g *GitHub) Available() error {
	if _, err := exec.LookPath("gh"); err != nil {
		return errors.New("igit pr needs the GitHub CLI: install gh and run `gh auth login`")
	}

	return nil
}

// publicHost is where gh sends API calls on its own.
const publicHost = "github.com"

// pullURLRe accepts any host, GitHub Enterprise lives on the company's own.
var pullURLRe = regexp.MustCompile(`^https?://([^/]+)/([^/]+)/([^/]+)/pull/(\d+)`)

// parsePullURL extracts host, owner and repository from a pull request URL.
func parsePullURL(url string) (host, owner, repo string, err error) {
	m := pullURLRe.FindStringSubmatch(url)
	if m == nil {
		return "", "", "", fmt.Errorf("unexpected pull request url %q", url)
	}

	return strings.ToLower(m[1]), m[2], m[3], nil
}

// api runs `gh api` against the host the pull request lives on.
func (g *GitHub) api(ctx context.Context, pr PullRequest, stdin string, args ...string) (string, error) {
	full := []string{"api"}
	if pr.Host != "" && pr.Host != publicHost {
		full = append(full, "--hostname", pr.Host)
	}

	return g.run(ctx, g.dir, "gh", stdin, append(full, args...)...)
}

// pages reads every page of a pull request list endpoint ("comments").
func (g *GitHub) pages(ctx context.Context, pr PullRequest, list string) (string, error) {
	return g.api(ctx, pr, "", "--paginate", "--slurp", "-H", acceptJSON, pullEndpoint(pr, list))
}

const acceptJSON = "Accept: application/vnd.github+json"

// pullEndpoint is the REST path of something that belongs to the pull request.
func pullEndpoint(pr PullRequest, what string) string {
	return fmt.Sprintf("repos/%s/%s/pulls/%d/%s", pr.Owner, pr.Repo, pr.Number, what)
}

// Resolve looks up a pull request through gh: ref is a number, a URL, a
// branch name or empty for the request of the current branch.
func (g *GitHub) Resolve(ctx context.Context, ref string) (PullRequest, error) {
	args := []string{"pr", "view"}
	if ref != "" {
		args = append(args, ref)
	}

	args = append(args, "--json", "number,url,title,baseRefName,headRefName,headRefOid")
	out, err := g.run(ctx, g.dir, "gh", "", args...)
	if err != nil {
		return PullRequest{}, fmt.Errorf("resolve pull request: %w", err)
	}

	var v struct {
		Number      int    `json:"number"`
		URL         string `json:"url"`
		Title       string `json:"title"`
		BaseRefName string `json:"baseRefName"`
		HeadRefName string `json:"headRefName"`
		HeadRefOid  string `json:"headRefOid"`
	}
	if uerr := json.Unmarshal([]byte(out), &v); uerr != nil {
		return PullRequest{}, fmt.Errorf("parse gh pr view output: %w", uerr)
	}

	host, owner, repo, err := parsePullURL(v.URL)
	if err != nil {
		return PullRequest{}, err
	}

	if v.HeadRefOid == "" || v.BaseRefName == "" {
		return PullRequest{}, fmt.Errorf("pull request #%d has no head commit or base branch", v.Number)
	}

	return PullRequest{
		Forge: KindGitHub,
		Host:  host, Owner: owner, Repo: repo, Number: v.Number, URL: normalizeLine(v.URL), Title: normalizeLine(v.Title),
		BaseRef: v.BaseRefName, HeadRef: v.HeadRefName, HeadSHA: v.HeadRefOid,
	}, nil
}

// Prepare fetches the pull request head and the base branch from the remote
// that points at the repository, then records the merge base the review
// starts from. Nothing is checked out.
func (g *GitHub) Prepare(ctx context.Context, pr *PullRequest) error {
	err := fetchRequest(ctx, g.run, g.dir, pr, pr.Owner+"/"+pr.Repo, fmt.Sprintf("refs/pull/%d/head", pr.Number), "pr")
	if err != nil {
		return err
	}

	return setMergeBase(ctx, g.run, g.dir, pr)
}

// Plan converts annotations into review comments. Every annotated line is
// checked against the pull request's own diff of that file (default three
// lines of context), because GitHub only anchors comments to lines that
// appear in the diff it shows. The rest is reported in Outside.
func (g *GitHub) Plan(ctx context.Context, pr PullRequest, annots []annot.Annotation) (Plan, error) {
	plan, _, err := anchor(ctx, g.run, g.dir, pr, annots)

	return plan, err
}

// Kind names the service.
func (g *GitHub) Kind() Kind { return KindGitHub }

// Verdicts returns every event, GitHub reviews accept all three.
func (g *GitHub) Verdicts() []Event { return slices.Clone(allVerdicts) }

// IsNoRequest reports whether err is gh telling that the current branch has
// no pull request.
func (g *GitHub) IsNoRequest(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no pull requests found")
}

// Submit posts the annotations as one review with the given verdict and
// returns where it landed.
func (g *GitHub) Submit(ctx context.Context, pr PullRequest, event Event, annots []annot.Annotation) (Submission, error) {
	plan, err := g.Plan(ctx, pr, annots)
	if err != nil {
		return Submission{}, err
	}

	review := Review{CommitID: pr.HeadSHA, Event: string(event), Comments: plan.Comments, Body: bodyFor(plan.Outside)}
	payload, err := json.Marshal(review)
	if err != nil {
		return Submission{}, fmt.Errorf("encode review: %w", err)
	}

	out, err := g.api(ctx, pr, string(payload), "-X", "POST", "-H", acceptJSON, pullEndpoint(pr, "reviews"), "--input", "-")
	if err != nil {
		return Submission{}, fmt.Errorf("post review: %w", err)
	}

	var resp struct {
		HTMLURL string `json:"html_url"`
	}
	_ = json.Unmarshal([]byte(out), &resp) // a missing url is not a failure, the review is posted
	url := normalizeLine(resp.HTMLURL)
	if url == "" {
		url = pr.URL
	}

	return Submission{URL: url, Event: event, Comments: len(plan.Comments), InBody: len(plan.Outside)}, nil
}

// Comments returns the pull request's review comments. Ones GitHub still
// anchors keep their line. Ones it no longer anchors, because the author
// changed the code under them, are re-anchored against the current head and
// marked outdated, so a second review never loses what the first one said.
// Every page is fetched.
func (g *GitHub) Comments(ctx context.Context, pr PullRequest) ([]LineComment, error) {
	out, err := g.pages(ctx, pr, "comments")
	if err != nil {
		return nil, fmt.Errorf("list review comments: %w", err)
	}

	type comment struct {
		Path        string `json:"path"`
		Line        *int   `json:"line"`
		OrigLine    *int   `json:"original_line"`
		OrigSHA     string `json:"original_commit_id"`
		SubjectType string `json:"subject_type"`
		Side        string `json:"side"`
		Body        string `json:"body"`
		User        struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	pages, err := decode[[][]comment](out, "review comments")
	if err != nil {
		return nil, err
	}

	var comments []LineComment
	for _, page := range pages {
		for _, c := range page {
			if c.Path == "" {
				continue // nothing to anchor it to, not even a file
			}

			lc := LineComment{Path: c.Path, Side: c.Side, Author: normalizeLine(c.User.Login), Body: normalizeBody(c.Body)}
			if lc.Side == "" {
				lc.Side = "RIGHT"
			}

			switch {
			case c.SubjectType == "file":
				// a comment on the file itself, it never had a line
			case c.Line != nil && *c.Line > 0:
				lc.Line = *c.Line
			default:
				// GitHub reports no current line: the code it sat on changed
				lc.Outdated, lc.OrigSHA = true, c.OrigSHA
				if c.OrigLine != nil {
					lc.OrigLine = *c.OrigLine
				}
			}

			comments = append(comments, lc)
		}
	}

	return reanchor(ctx, g.run, g.dir, pr, comments), nil
}

// ListOpen returns the repository's open pull requests, newest first.
func (g *GitHub) ListOpen(ctx context.Context) ([]Summary, error) {
	out, err := g.run(ctx, g.dir, "gh", "", "pr", "list", "--state", "open", "--limit", "100", "--json", "number,title,author,headRefName,isDraft")
	if err != nil {
		return nil, fmt.Errorf("list pull requests: %w", err)
	}

	type request struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		HeadRefName string `json:"headRefName"`
		IsDraft     bool   `json:"isDraft"`
		Author      struct {
			Login string `json:"login"`
		} `json:"author"`
	}
	v, err := decode[[]request](out, "pull request list")
	if err != nil {
		return nil, err
	}

	var list []Summary
	for _, p := range v {
		list = append(list, newSummary(p.Number, p.Title, p.Author.Login, p.HeadRefName, p.IsDraft))
	}

	return list, nil
}

// Since resolves what an incremental review starts from. An empty rev asks
// GitHub for the commit this user last submitted a review on.
func (g *GitHub) Since(ctx context.Context, pr PullRequest, rev string) (Baseline, error) {
	if rev == "" {
		last, err := g.lastReviewed(ctx, pr)
		if err != nil || last == "" {
			return Baseline{}, err
		}

		rev = last
	}

	return baselineFor(ctx, g.run, g.dir, pr, rev)
}

// lastReviewed is the commit the authenticated user last submitted a review
// on, empty when there is none. Pending reviews are drafts and are skipped, a
// dismissed one still says what was last looked at.
func (g *GitHub) lastReviewed(ctx context.Context, pr PullRequest) (string, error) {
	login, err := g.login(ctx, pr)
	if err != nil || login == "" {
		return "", err
	}

	out, err := g.pages(ctx, pr, "reviews")
	if err != nil {
		return "", fmt.Errorf("list reviews: %w", err)
	}

	type review struct {
		ID          int64  `json:"id"`
		State       string `json:"state"`
		CommitID    string `json:"commit_id"`
		SubmittedAt string `json:"submitted_at"`
		User        struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	pages, err := decode[[][]review](out, "reviews")
	if err != nil {
		return "", err
	}

	var bestAt string
	var bestID int64
	var commit string
	for _, page := range pages {
		for _, r := range page {
			if r.User.Login != login || r.CommitID == "" || r.State == "PENDING" {
				continue
			}

			if cmp.Or(cmp.Compare(r.SubmittedAt, bestAt), cmp.Compare(r.ID, bestID)) > 0 {
				bestAt, bestID, commit = r.SubmittedAt, r.ID, r.CommitID
			}
		}
	}

	return commit, nil
}

// login is the user gh acts as.
func (g *GitHub) login(ctx context.Context, pr PullRequest) (string, error) {
	out, err := g.api(ctx, pr, "", "user")
	if err != nil {
		return "", fmt.Errorf("current user: %w", err)
	}

	v, err := decode[struct {
		Login string `json:"login"`
	}](out, "current user")

	return v.Login, err
}
