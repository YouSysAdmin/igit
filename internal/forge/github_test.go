package forge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
)

// call records one command the fake runner saw.
type call struct {
	name  string
	args  []string
	stdin string
}

// fakeRunner answers commands from a table keyed by "name arg0 arg1..." prefix
// and records every call.
type fakeRunner struct {
	calls   []call
	answers map[string]string // key prefix -> stdout
	first   map[string]string // key prefix -> stdout for the first matching call only
	fail    map[string]string // key prefix -> stderr (error)
}

func (f *fakeRunner) run(_ context.Context, _, name, stdin string, args ...string) (string, error) {
	// the configuration overrides in front of the subcommand are not what a
	// test matches on
	for name == "git" && len(args) > 2 && args[0] == "-c" {
		args = args[2:]
	}

	f.calls = append(f.calls, call{name: name, args: args, stdin: stdin})
	key := name + " " + strings.Join(args, " ")
	for prefix, out := range f.first {
		if strings.HasPrefix(key, prefix) {
			delete(f.first, prefix)

			return out, nil
		}
	}

	for prefix, stderr := range f.fail {
		if strings.HasPrefix(key, prefix) {
			return "", &CommandError{Name: name, Args: args, Stderr: stderr, Err: errors.New("exit status 1")}
		}
	}

	for prefix, out := range f.answers {
		if strings.HasPrefix(key, prefix) {
			return out, nil
		}
	}

	return "", nil
}

func (f *fakeRunner) has(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c.name+" "+strings.Join(c.args, " "), prefix) {
			return true
		}
	}

	return false
}

const prJSON = `{"number":12,"url":"https://github.com/acme/widgets/pull/12","title":" Fix parser ","baseRefName":"main","headRefName":"fix-parser","headRefOid":"abc123"}`

const fileDiff = `diff --git a/pkg/a.go b/pkg/a.go
index 1..2 100644
--- a/pkg/a.go
+++ b/pkg/a.go
@@ -10,7 +10,8 @@ func f() {
 ctx1
 ctx2
-old
+new1
+new2
 ctx3
 ctx4
 ctx5
`

func TestParsePullURL(t *testing.T) {
	host, owner, repo, err := parsePullURL("https://github.com/acme/widgets/pull/12")
	require.NoError(t, err)
	assert.Equal(t, "github.com", host)
	assert.Equal(t, "acme", owner)
	assert.Equal(t, "widgets", repo)

	host, owner, repo, err = parsePullURL("https://git.acme.example/platform/api/pull/7")
	require.NoError(t, err, "GitHub Enterprise lives on any host")
	assert.Equal(t, []string{"git.acme.example", "platform", "api"}, []string{host, owner, repo})

	_, _, _, err = parsePullURL("https://example.com/x")
	require.Error(t, err)
}

func TestPullRequest_RefAndLabel(t *testing.T) {
	pr := PullRequest{Number: 7, Title: "T", MergeBase: "base", HeadSHA: "head"}
	assert.Equal(t, "base..head", pr.Ref())
	assert.Equal(t, "PR #7: T", pr.Label())
	assert.Equal(t, "PR #7", PullRequest{Number: 7}.Label())
}

func TestGitHub_Resolve(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"gh pr view": prJSON}}
	g := NewWithRunner("/repo", f.run)
	pr, err := g.Resolve(t.Context(), "12")
	require.NoError(t, err)
	assert.Equal(t, PullRequest{Forge: KindGitHub, Host: "github.com", Owner: "acme", Repo: "widgets", Number: 12, URL: "https://github.com/acme/widgets/pull/12",
		Title: "Fix parser", BaseRef: "main", HeadRef: "fix-parser", HeadSHA: "abc123"}, pr)
	assert.Equal(t, []string{"pr", "view", "12", "--json", "number,url,title,baseRefName,headRefName,headRefOid"}, f.calls[0].args)

	// without a ref gh resolves the current branch
	_, err = g.Resolve(t.Context(), "")
	require.NoError(t, err)
	assert.Equal(t, "view", f.calls[1].args[1])
	assert.Equal(t, "--json", f.calls[1].args[2])

	f.fail = map[string]string{"gh pr view": "no pull requests found for branch \"main\"\nmore"}
	_, err = g.Resolve(t.Context(), "")
	require.ErrorContains(t, err, "no pull requests found")
	assert.NotContains(t, err.Error(), "more", "only the first stderr line is in the message")
}

func TestGitHub_Prepare(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{
		"git remote -v":  "upstream\tgit@github.com:Acme/Widgets.git (fetch)\nupstream\tgit@github.com:Acme/Widgets.git (push)\norigin\thttps://github.com/me/widgets.git (fetch)\n",
		"git merge-base": "mb0000\n",
	}}
	g := NewWithRunner("/repo", f.run)
	pr := PullRequest{Owner: "acme", Repo: "widgets", Number: 12, BaseRef: "main", HeadSHA: "abc123"}
	require.NoError(t, g.Prepare(t.Context(), &pr))
	assert.Equal(t, "upstream", pr.Remote, "the remote whose url names the repository, matched case-insensitively")
	assert.Equal(t, "mb0000", pr.MergeBase)
	assert.True(t, f.has("git fetch --no-tags --no-write-fetch-head upstream +refs/pull/12/head:refs/remotes/upstream/pr/12 +refs/heads/main:refs/remotes/upstream/main"))
	assert.True(t, f.has("git merge-base upstream/main abc123"))

	// no matching remote falls back to origin. A failed fetch is reported
	f2 := &fakeRunner{answers: map[string]string{"git remote -v": "origin\tgit@github.com:other/repo.git (fetch)\n"}, fail: map[string]string{"git fetch": "fatal: couldn't find remote ref"}}
	pr2 := PullRequest{Owner: "acme", Repo: "widgets", Number: 3, BaseRef: "main", HeadSHA: "h"}
	err := NewWithRunner("/repo", f2.run).Prepare(t.Context(), &pr2)
	require.ErrorContains(t, err, "fetch pull request #3 from origin")
	require.ErrorContains(t, err, "no git remote of this clone points at acme/widgets")

	// origin answers, but for a project that does not have the head: request 3
	// of another repository is never reviewed
	f3 := &fakeRunner{answers: f2.answers, fail: map[string]string{"git cat-file -e h": "missing"}}
	err = NewWithRunner("/repo", f3.run).Prepare(t.Context(), &pr2)
	require.ErrorContains(t, err, "no git remote of this clone points at acme/widgets")
	assert.Empty(t, pr2.Remote)
}

func TestGitHub_Plan(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"git diff": fileDiff}}
	g := NewWithRunner("/repo", f.run)
	pr := PullRequest{MergeBase: "mb", HeadSHA: "head"}
	annots := []annot.Annotation{
		{File: "pkg/a.go", Line: 13, Type: "+", Comment: "added line"},         // new1
		{File: "pkg/a.go", Line: 12, Type: "-", Comment: "removed line"},       // old
		{File: "pkg/a.go", Line: 11, Type: " ", Comment: "context line"},       // ctx2 (new numbering)
		{File: "pkg/a.go", Line: 13, EndLine: 14, Type: "+", Comment: "range"}, // new1..new2
		{File: "pkg/a.go", Line: 13, EndLine: 40, Type: "+", Comment: "range end outside collapses"},
		{File: "pkg/a.go", Line: 99, Type: " ", Comment: "far away"},
		{File: "pkg/a.go", Line: 0, Comment: "whole file"},
	}
	plan, err := g.Plan(t.Context(), pr, annots)
	require.NoError(t, err)
	require.Len(t, plan.Comments, 5)
	assert.Equal(t, Comment{Path: "pkg/a.go", Body: "added line", Line: 13, Side: "RIGHT"}, plan.Comments[0])
	assert.Equal(t, Comment{Path: "pkg/a.go", Body: "removed line", Line: 12, Side: "LEFT"}, plan.Comments[1])
	assert.Equal(t, Comment{Path: "pkg/a.go", Body: "context line", Line: 11, Side: "RIGHT"}, plan.Comments[2])
	assert.Equal(t, Comment{Path: "pkg/a.go", Body: "range", Line: 14, Side: "RIGHT", StartLine: 13, StartSide: "RIGHT"}, plan.Comments[3])
	assert.Equal(t, Comment{Path: "pkg/a.go", Body: "range end outside collapses", Line: 13, Side: "RIGHT"}, plan.Comments[4])
	require.Len(t, plan.Outside, 2)
	assert.Equal(t, 99, plan.Outside[0].Line)
	assert.Equal(t, 0, plan.Outside[1].Line)

	diffCalls := 0
	for _, c := range f.calls {
		if c.name == "git" && c.args[0] == "diff" {
			diffCalls++
			assert.Equal(t, []string{"diff", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/", "-M", "-U3", "--inter-hunk-context=0", "mb", "head", "--", "pkg/a.go"}, c.args)
		}
	}

	assert.Equal(t, 1, diffCalls, "one diff per annotated file")
}

func TestGitHub_Plan_emptyDiffAndErrors(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"git diff": "\n"}}
	g := NewWithRunner("/repo", f.run)
	plan, err := g.Plan(t.Context(), PullRequest{}, []annot.Annotation{{File: "gone.go", Line: 1, Type: "+", Comment: "x"}})
	require.NoError(t, err)
	assert.Empty(t, plan.Comments)
	assert.Len(t, plan.Outside, 1, "a file without a diff cannot anchor anything")

	f.fail = map[string]string{"git diff": "fatal: bad revision"}
	_, err = g.Plan(t.Context(), PullRequest{}, []annot.Annotation{{File: "a.go", Line: 1, Type: "+"}})
	require.ErrorContains(t, err, "diff a.go")
}

func TestGitHub_Submit(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{
		"git diff": fileDiff,
		"gh api":   `{"id":1,"html_url":"https://github.com/acme/widgets/pull/12#pullrequestreview-1"}`,
	}}
	g := NewWithRunner("/repo", f.run)
	pr := PullRequest{Owner: "acme", Repo: "widgets", Number: 12, URL: "https://github.com/acme/widgets/pull/12", MergeBase: "mb", HeadSHA: "abc123"}
	annots := []annot.Annotation{
		{File: "pkg/a.go", Line: 13, Type: "+", Comment: "added"},
		{File: "pkg/a.go", Line: 99, Type: " ", Comment: "far"},
		{File: "pkg/a.go", Line: 0, Comment: "file note"},
	}
	sub, err := g.Submit(t.Context(), pr, EventRequestChanges, annots)
	require.NoError(t, err)
	assert.Equal(t, Submission{URL: "https://github.com/acme/widgets/pull/12#pullrequestreview-1", Event: EventRequestChanges, Comments: 1, InBody: 2}, sub)

	var api call
	for _, c := range f.calls {
		if c.name == "gh" {
			api = c
		}
	}

	assert.Equal(t, []string{"api", "-X", "POST", "-H", "Accept: application/vnd.github+json", "repos/acme/widgets/pulls/12/reviews", "--input", "-"}, api.args)
	var review Review
	require.NoError(t, json.Unmarshal([]byte(api.stdin), &review))
	assert.Equal(t, "abc123", review.CommitID)
	assert.Equal(t, "REQUEST_CHANGES", review.Event)
	require.Len(t, review.Comments, 1)
	assert.Equal(t, Comment{Path: "pkg/a.go", Body: "added", Line: 13, Side: "RIGHT"}, review.Comments[0])
	assert.Contains(t, review.Body, "- `pkg/a.go`: file note")
	assert.Contains(t, review.Body, "- `pkg/a.go:99`: far")
	assert.Less(t, strings.Index(review.Body, "`pkg/a.go`:"), strings.Index(review.Body, "`pkg/a.go:99`"), "file notes sort first")
	assert.NotContains(t, api.stdin, "start_line", "single-line comments carry no range fields")
}

func TestGitHub_Submit_errorsAndFallbackURL(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"git diff": fileDiff, "gh api": "not json"}}
	g := NewWithRunner("/repo", f.run)
	pr := PullRequest{Owner: "a", Repo: "b", Number: 1, URL: "https://github.com/a/b/pull/1", MergeBase: "mb", HeadSHA: "h"}
	sub, err := g.Submit(t.Context(), pr, EventApprove, nil)
	require.NoError(t, err)
	assert.Equal(t, pr.URL, sub.URL, "an unparsable response falls back to the pull request url")
	assert.Equal(t, 0, sub.Comments)

	f.fail = map[string]string{"gh api": "HTTP 422: Validation Failed\n{\"message\":\"Unprocessable\"}"}
	_, err = g.Submit(t.Context(), pr, EventApprove, nil)
	require.ErrorContains(t, err, "post review")
	assert.ErrorContains(t, err, "HTTP 422")
}

func TestBodyFor(t *testing.T) {
	assert.Empty(t, bodyFor(nil))
	body := bodyFor([]annot.Annotation{
		{File: "z.go", Line: 5, EndLine: 9, Comment: "range"},
		{File: "a.go", Line: 3, Comment: " trimmed \n"},
	})
	assert.Equal(t, "Notes that do not map to a diff line:\n\n- `a.go:3`: trimmed\n- `z.go:5-9`: range", body)
}

func TestCommandError(t *testing.T) {
	e := &CommandError{Name: "gh", Args: []string{"api"}, Err: errors.New("exit status 1")}
	assert.Equal(t, "gh api: exit status 1", e.Error(), "without stderr the exec error is used")
	assert.Equal(t, "exit status 1", e.Unwrap().Error())
}

func TestGitHub_Comments(t *testing.T) {
	const oldSHA = "1111111111111111111111111111111111111111"
	pages := `[[{"path":"a.go","line":13,"side":"RIGHT","body":" looks off ","user":{"login":"alice"}},
	{"path":"a.go","line":null,"original_line":3,"original_commit_id":"` + oldSHA + `","side":"RIGHT","body":"outdated","user":{"login":"bob"}},
	{"path":"b.go","line":20,"start_line":18,"side":"LEFT","body":"range","user":{"login":"carol"}},
	{"path":"c.go","line":4,"body":"no side","user":{"login":"dan"}}],
	[{"path":"d.go","line":1,"side":"RIGHT","body":"page two","user":{"login":"eve"}},
	{"path":"e.go","line":null,"subject_type":"file","side":"RIGHT","body":"whole file","user":{"login":"frank"}}]]`
	// old line 3 of a.go survived as new line 5
	diff := "--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,5 @@\n+one\n+two\n ctx1\n ctx2\n keep\n"
	f := &fakeRunner{answers: map[string]string{
		"gh api --paginate --slurp": pages,
		"git rev-parse":             oldSHA,
		"git diff":                  diff,
	}}
	g := NewWithRunner("/repo", f.run)
	got, err := g.Comments(t.Context(), PullRequest{Owner: "o", Repo: "r", Number: 3, HeadSHA: "head"})
	require.NoError(t, err)
	assert.Equal(t, []LineComment{
		{Path: "a.go", Line: 13, Side: "RIGHT", Author: "alice", Body: "looks off"},
		{Path: "a.go", Line: 5, Side: "RIGHT", Author: "bob", Body: "outdated", Outdated: true, OrigLine: 3, OrigSHA: oldSHA},
		{Path: "b.go", Line: 20, Side: "LEFT", Author: "carol", Body: "range"},
		{Path: "c.go", Line: 4, Side: "RIGHT", Author: "dan", Body: "no side"},
		{Path: "d.go", Line: 1, Side: "RIGHT", Author: "eve", Body: "page two"},
		{Path: "e.go", Side: "RIGHT", Author: "frank", Body: "whole file"},
	}, got, "an outdated comment is re-anchored, a file comment keeps no line, every page is read, a missing side means RIGHT")
	assert.Contains(t, strings.Join(f.calls[0].args, " "), "repos/o/r/pulls/3/comments")

	empty := &fakeRunner{answers: map[string]string{"gh api": ""}}
	got, err = NewWithRunner("/repo", empty.run).Comments(t.Context(), PullRequest{})
	require.NoError(t, err)
	assert.Empty(t, got)

	broken := &fakeRunner{fail: map[string]string{"gh api": "HTTP 404"}}
	_, err = NewWithRunner("/repo", broken.run).Comments(t.Context(), PullRequest{})
	require.ErrorContains(t, err, "list review comments")
}

func TestGitHub_ListOpen(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"gh pr list": `[{"number":9,"title":" Nine ","headRefName":"nine","isDraft":true,"author":{"login":"al"}},{"number":8,"title":"Eight","headRefName":"eight","isDraft":false,"author":{"login":"bo"}}]`}}
	list, err := NewWithRunner("/repo", f.run).ListOpen(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Summary{{Number: 9, Title: "Nine", Author: "al", Branch: "nine", Draft: true}, {Number: 8, Title: "Eight", Author: "bo", Branch: "eight"}}, list)
	assert.Equal(t, []string{"pr", "list", "--state", "open", "--limit", "100", "--json", "number,title,author,headRefName,isDraft"}, f.calls[0].args)
}

func TestGitHub_IsNoRequest(t *testing.T) {
	g := NewWithRunner("/repo", nil)
	assert.True(t, g.IsNoRequest(errors.New("gh pr view: no pull requests found for branch \"main\"")))
	assert.False(t, g.IsNoRequest(errors.New("HTTP 401")))
	assert.False(t, g.IsNoRequest(nil))
}

func TestGitHub_Since(t *testing.T) {
	const (
		mine   = "1111111111111111111111111111111111111111"
		theirs = "2222222222222222222222222222222222222222"
	)
	pr := PullRequest{Owner: "o", Repo: "r", Number: 3, HeadSHA: "head", Remote: "origin"}
	user := `{"login":"alice"}`

	t.Run("the newest submitted review of this user wins", func(t *testing.T) {
		reviews := `[[{"id":1,"state":"COMMENTED","commit_id":"` + theirs + `","submitted_at":"2026-01-03T00:00:00Z","user":{"login":"bob"}},
		{"id":2,"state":"APPROVED","commit_id":"old","submitted_at":"2026-01-01T00:00:00Z","user":{"login":"alice"}},
		{"id":3,"state":"COMMENTED","commit_id":"` + mine + `","submitted_at":"2026-01-02T00:00:00Z","user":{"login":"alice"}},
		{"id":4,"state":"PENDING","commit_id":"draft","submitted_at":"2026-01-09T00:00:00Z","user":{"login":"alice"}}]]`
		f := &fakeRunner{answers: map[string]string{
			"gh api user":               user,
			"gh api --paginate --slurp": reviews,
			"git rev-parse":             mine,
			"git merge-base":            "",
		}}
		g := NewWithRunner("/repo", f.run)
		b, err := g.Since(t.Context(), pr, "")
		require.NoError(t, err)
		assert.Equal(t, mine, b.Commit, "another user's review and this user's draft are both skipped")
	})

	t.Run("no review of this user is not an error", func(t *testing.T) {
		f := &fakeRunner{answers: map[string]string{
			"gh api user":               user,
			"gh api --paginate --slurp": `[[{"id":1,"state":"COMMENTED","commit_id":"x","submitted_at":"2026-01-01T00:00:00Z","user":{"login":"bob"}}]]`,
		}}
		g := NewWithRunner("/repo", f.run)
		b, err := g.Since(t.Context(), pr, "")
		require.NoError(t, err)
		assert.Empty(t, b.Commit, "the caller falls back to the full request diff")
	})

	t.Run("an explicit revision never asks who the user is", func(t *testing.T) {
		f := &fakeRunner{answers: map[string]string{"git rev-parse": mine, "git merge-base": ""}}
		g := NewWithRunner("/repo", f.run)
		b, err := g.Since(t.Context(), pr, "HEAD~3")
		require.NoError(t, err)
		assert.Equal(t, mine, b.Commit)
		for _, c := range f.calls {
			assert.NotEqual(t, "gh", c.name, "no API call is needed for a revision the user named")
		}
	})

	t.Run("a rewritten branch is reported", func(t *testing.T) {
		f := &fakeRunner{
			answers: map[string]string{"git rev-parse": mine},
			fail:    map[string]string{"git merge-base --is-ancestor": "not an ancestor"},
		}
		g := NewWithRunner("/repo", f.run)
		b, err := g.Since(t.Context(), pr, mine)
		require.NoError(t, err)
		assert.True(t, b.Rewritten)
	})

	t.Run("an unreadable revision is an error", func(t *testing.T) {
		f := &fakeRunner{fail: map[string]string{"git rev-parse": "unknown revision", "git fetch": "refused"}}
		g := NewWithRunner("/repo", f.run)
		_, err := g.Since(t.Context(), pr, mine)
		require.ErrorContains(t, err, "cannot read commit")
	})
}

func TestGitHub_enterpriseHost(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{
		"gh pr view": strings.ReplaceAll(prJSON, "github.com", "Git.acme.example"),
		"gh api --hostname git.acme.example user": `{"login":"al"}`,
	}}
	g := NewWithRunner("/repo", f.run)
	pr, err := g.Resolve(t.Context(), "12")
	require.NoError(t, err)

	_, err = g.Comments(t.Context(), pr)
	require.NoError(t, err)
	_, err = g.Since(t.Context(), pr, "")
	require.NoError(t, err)
	_, err = g.Submit(t.Context(), pr, EventApprove, nil)
	require.NoError(t, err)

	apiCalls := 0
	for _, c := range f.calls {
		if c.name == "gh" && c.args[0] == "api" {
			apiCalls++
			assert.Equal(t, []string{"--hostname", "git.acme.example"}, c.args[1:3])
		}
	}

	assert.Equal(t, 4, apiCalls)
}

func TestRemoteTextIsSanitized(t *testing.T) {
	const esc = `\u001b]52;c;ZXZpbA==\u0007\u001b[2J`
	f := &fakeRunner{answers: map[string]string{
		"gh pr view":    strings.Replace(prJSON, " Fix parser ", esc+`Fix\nparser`, 1),
		"gh pr list":    `[{"number":1,"title":"` + esc + `t","headRefName":"b` + esc + `","author":{"login":"a` + esc + `"}}]`,
		"gh api":        `[[{"path":"a.go","line":1,"body":"` + esc + `one\r\ntwo","user":{"login":"` + esc + `al"}}]]`,
		"glab mr view":  strings.Replace(mrJSON, " Add thing ", esc+"Add", 1),
		"glab mr list":  `[{"iid":1,"title":"` + esc + `t","source_branch":"b","author":{"username":"` + esc + `a"}}]`,
		"glab api --pa": `[{"notes":[{"type":"DiffNote","body":"` + esc + `x","author":{"username":"` + esc + `al"},"position":{"new_path":"a","new_line":1}}]}]`,
	}}

	for _, c := range []Client{NewWithRunner("/repo", f.run), NewGitLabWithRunner("/repo", f.run)} {
		pr, err := c.Resolve(t.Context(), "1")
		require.NoError(t, err)
		assert.NotContains(t, pr.Title, "\x1b")
		assert.NotContains(t, pr.Title, "\n")

		list, err := c.ListOpen(t.Context())
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.NotContains(t, list[0].Title+list[0].Author+list[0].Branch, "\x1b")

		comments, err := c.Comments(t.Context(), pr)
		require.NoError(t, err)
		require.Len(t, comments, 1)
		assert.NotContains(t, comments[0].Body+comments[0].Author, "\x1b")
		assert.NotContains(t, comments[0].Body+comments[0].Author, "\x07")
	}

	got := normalizeBody("one\r\ntwo\tx")
	assert.Equal(t, "one\ntwo\tx", got, "line breaks and tabs stay")

	e := &CommandError{Name: "gh", Stderr: "\x1b[31mbad\x1b[0m\nmore"}
	assert.Equal(t, "gh : bad", e.Error())
}
