package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/forge"
	"github.com/yousysadmin/igit/internal/session"
	"github.com/yousysadmin/igit/internal/tui"
)

func fixedNow() time.Time { return time.Date(2026, 9, 18, 14, 5, 9, 0, time.UTC) }

func TestWriteAnnotationOutput_Precedence(t *testing.T) {
	const output = "## file.go:1 (+)\ncomment\n"

	t.Run("session path beats --output and --output-dir", func(t *testing.T) {
		dir := t.TempDir()
		sessionPath := filepath.Join(dir, "session.md")
		flagPath := filepath.Join(dir, "flag.md")
		var stdout, stderr bytes.Buffer
		err := writeAnnotationOutput(annotationOutputReq{
			opts:          options{Review: reviewOptions{Output: flagPath, OutputDir: filepath.Join(dir, "out")}},
			output:        output,
			sessionOutput: sessionPath,
			stdout:        &stdout,
			stderr:        &stderr,
		})
		require.NoError(t, err)
		assert.FileExists(t, sessionPath)
		assert.NoFileExists(t, flagPath)
		assert.NoDirExists(t, filepath.Join(dir, "out"))
		assert.Empty(t, stdout.String(), "a file destination keeps stdout silent")
		assert.Empty(t, stderr.String())
	})

	t.Run("--output beats --output-dir", func(t *testing.T) {
		dir := t.TempDir()
		flagPath := filepath.Join(dir, "flag.md")
		var stdout bytes.Buffer
		err := writeAnnotationOutput(annotationOutputReq{
			opts:   options{Review: reviewOptions{Output: flagPath, OutputDir: filepath.Join(dir, "out")}},
			output: output,
			stdout: &stdout,
		})
		require.NoError(t, err)
		assert.FileExists(t, flagPath)
		assert.NoDirExists(t, filepath.Join(dir, "out"))
		assert.Empty(t, stdout.String())
	})

	t.Run("--output-dir writes timestamped file and still prints to stdout", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "reviews")
		var stdout, stderr bytes.Buffer
		err := writeAnnotationOutput(annotationOutputReq{
			opts:      options{Review: reviewOptions{OutputDir: outDir}},
			output:    output,
			repoLabel: "igit",
			stdout:    &stdout,
			stderr:    &stderr,
			now:       fixedNow,
		})
		require.NoError(t, err)
		want := filepath.Join(outDir, "igit-2026-09-18T14-05-09.md")
		got, rerr := os.ReadFile(want) //nolint:gosec // test reads a file under t.TempDir
		require.NoError(t, rerr)
		assert.Equal(t, output, string(got))
		assert.Equal(t, output, stdout.String())
		assert.Equal(t, "annotations saved to "+want+"\n", stderr.String())
	})

	t.Run("--output-dir expands ~", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		var stdout bytes.Buffer
		err := writeAnnotationOutput(annotationOutputReq{
			opts:   options{Review: reviewOptions{OutputDir: "~/reviews"}},
			output: output,
			stdout: &stdout,
			now:    fixedNow,
		})
		require.NoError(t, err)
		assert.FileExists(t, filepath.Join(home, "reviews", "review-2026-09-18T14-05-09.md"))
	})

	t.Run("--output-dir under a regular file fails", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "blocker")
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
		var stdout bytes.Buffer
		err := writeAnnotationOutput(annotationOutputReq{
			opts:   options{Review: reviewOptions{OutputDir: blocker}},
			output: output,
			stdout: &stdout,
			now:    fixedNow,
		})
		require.Error(t, err)
		assert.Empty(t, stdout.String())
	})

	t.Run("nil stderr is tolerated", func(t *testing.T) {
		var stdout bytes.Buffer
		err := writeAnnotationOutput(annotationOutputReq{
			opts:   options{Review: reviewOptions{OutputDir: t.TempDir()}},
			output: output,
			stdout: &stdout,
			now:    fixedNow,
		})
		require.NoError(t, err)
		assert.Equal(t, output, stdout.String())
	})
}

func TestFinalize_SessionOutputPath(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "chosen.md")
	var stdout bytes.Buffer
	err := finalize(finalizeReq{
		opts:          options{Review: reviewOptions{HistoryMax: 20, HistoryDir: t.TempDir()}},
		annotations:   parseRecords(t, "## a.go:1 (+)\nx\n"),
		workDir:       "repo",
		sessionOutput: sessionPath,
		stdout:        &stdout,
	})
	require.NoError(t, err)
	assert.FileExists(t, sessionPath)
	assert.Empty(t, stdout.String())
}

func TestOutputPathFuncs(t *testing.T) {
	work := t.TempDir()
	defaultFn, saveAsFn := outputPathFuncs(options{}, "repo", work)
	assert.Empty(t, defaultFn(), "no --output-dir means no default destination")
	got := saveAsFn()
	assert.Equal(t, work, filepath.Dir(got))
	assert.Regexp(t, `^repo-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.md$`, filepath.Base(got))

	outDir := filepath.Join(t.TempDir(), "out")
	defaultFn, saveAsFn = outputPathFuncs(options{Review: reviewOptions{OutputDir: outDir}}, "repo", work)
	assert.Equal(t, outDir, filepath.Dir(defaultFn()))
	assert.Equal(t, outDir, filepath.Dir(saveAsFn()))
}

func TestOutputDirPath_defaultsToNow(t *testing.T) {
	got := outputDirPath("/tmp/x", "r", nil)
	assert.Equal(t, "/tmp/x", filepath.Dir(got))
	assert.Regexp(t, `^r-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.md$`, filepath.Base(got))
}

func TestFinalize_RestoredSessionClearsTheEntry(t *testing.T) {
	histDir := t.TempDir()
	workDir := t.TempDir()
	opts := options{Review: reviewOptions{HistoryMax: 20, HistoryDir: histDir}}
	entry := historyEntry(t, opts, workDir, "")

	var stdout bytes.Buffer
	require.NoError(t, finalize(finalizeReq{
		opts: opts, annotations: parseRecords(t, "## a.go:1 (+)\nx\n"), workDir: workDir, stdout: &stdout,
	}))
	require.FileExists(t, entry)

	// a session that only browsed leaves the saved review alone
	require.NoError(t, finalize(finalizeReq{opts: opts, workDir: workDir, stdout: &stdout}))
	assert.FileExists(t, entry)

	// continuing that review and deleting every annotation clears it
	require.NoError(t, finalize(finalizeReq{opts: opts, workDir: workDir, restored: true, stdout: &stdout}))
	assert.NoFileExists(t, entry)
	assert.Equal(t, "## a.go:1 (+)\nx\n", stdout.String(), "an empty review writes no output")
}

func TestFinalize_PostedReviewClearsTheEntry(t *testing.T) {
	workDir := t.TempDir()
	opts := options{Review: reviewOptions{HistoryMax: 20, HistoryDir: t.TempDir()}}
	request := forge.PullRequest{Number: 7, Forge: forge.KindGitLab, HeadSHA: "0123456789abcdef"}
	entry := filepath.Join(filepath.Dir(historyEntry(t, opts, workDir, "")), "mr-7.md")
	annotations := parseRecords(t, "## a.go:1 (+)\nx\n")

	// a session that quits without posting keeps its draft
	var stdout, stderr bytes.Buffer
	req := finalizeReq{
		opts: opts, annotations: annotations, workDir: workDir, request: request, stdout: &stdout, stderr: &stderr,
	}
	require.NoError(t, finalize(req))
	require.FileExists(t, entry)

	// posting the review hands the annotations to the request, so the draft goes
	stdout.Reset()
	req.submission, req.posted = &tui.PRSubmission{Event: tui.PRComment, Comments: 1, URL: "u"}, annotations
	require.NoError(t, finalize(req))
	assert.NoFileExists(t, entry, "a posted review is not restored next session")
	assert.Equal(t, "## a.go:1 (+)\nx\n", stdout.String(), "the local output is still written")
	assert.Contains(t, stderr.String(), "commented on the merge request")
	assert.Equal(t, request.HeadSHA, historyCommitFor(opts, workDir, request), "--since=review still knows the commit")
}

func TestFinalize_PartlyPostedReviewKeepsTheRest(t *testing.T) {
	for _, discarded := range []bool{false, true} {
		t.Run(fmt.Sprintf("discarded %t", discarded), func(t *testing.T) { partlyPosted(t, discarded) })
	}
}

func partlyPosted(t *testing.T, discarded bool) {
	t.Helper()
	workDir := t.TempDir()
	opts := options{Review: reviewOptions{HistoryMax: 20, HistoryDir: t.TempDir()}}
	all := parseRecords(t, "## a.go:1 (+)\nposted\n\n## a.go:2 (+)\nadded later\n")
	require.NoError(t, finalize(finalizeReq{
		opts: opts, annotations: all, posted: all[:1], submission: &tui.PRSubmission{Event: tui.PRComment}, discarded: discarded,
		workDir: workDir, request: forge.PullRequest{Number: 7}, stdout: &bytes.Buffer{},
	}))

	entry, err := session.ReadEntry(filepath.Join(filepath.Dir(historyEntry(t, opts, workDir, "")), "pr-7.md"))
	require.NoError(t, err)
	assert.Equal(t, all[1:], entry.Records)
}

func TestFinalize_UnplacedAnnotationsStaySaved(t *testing.T) {
	workDir := t.TempDir()
	opts := options{Review: reviewOptions{HistoryMax: 20, HistoryDir: t.TempDir()}}
	unplaced := parseRecords(t, "## gone.go:4 (+)\nold\n")
	var stdout bytes.Buffer
	req := finalizeReq{
		opts: opts, annotations: parseRecords(t, "## a.go:1 (+)\nnew\n"), unplaced: unplaced,
		restored: true, workDir: workDir, stdout: &stdout,
	}
	require.NoError(t, finalize(req))
	assert.Equal(t, "## a.go:1 (+)\nnew\n", stdout.String(), "the output holds what the session showed")

	entry, err := session.ReadEntry(historyEntry(t, opts, workDir, ""))
	require.NoError(t, err)
	require.Len(t, entry.Records, 2)

	// deleting the visible ones does not take the others along
	req.annotations = nil
	require.NoError(t, finalize(req))
	entry, err = session.ReadEntry(historyEntry(t, opts, workDir, ""))
	require.NoError(t, err)
	assert.Equal(t, unplaced, entry.Records)
}

func TestFinalize_CrashedTUISavesTheHistory(t *testing.T) {
	workDir := t.TempDir()
	opts := options{Review: reviewOptions{HistoryMax: 20, HistoryDir: t.TempDir()}}
	var stdout bytes.Buffer
	req := finalizeReq{
		opts: opts, annotations: parseRecords(t, "## a.go:1 (+)\nx\n"), workDir: workDir,
		runErr: errors.New("program was killed"), stdout: &stdout,
	}
	require.ErrorContains(t, finalize(req), "TUI error: program was killed")
	assert.FileExists(t, historyEntry(t, opts, workDir, ""))
	assert.Empty(t, stdout.String())

	req.signaled = true
	require.NoError(t, finalize(req), "a hangup explains the error")
}

func TestFinalize_VerdictWithoutAnnotations(t *testing.T) {
	var stdout, stderr bytes.Buffer
	opts := options{Review: reviewOptions{HistoryMax: 20, HistoryDir: t.TempDir()}}
	request := forge.PullRequest{Number: 7, HeadSHA: "abc"}
	require.NoError(t, finalize(finalizeReq{
		opts: opts, workDir: "/r", request: request, submission: &tui.PRSubmission{Event: tui.PRApprove, URL: "u"},
		stdout: &stdout, stderr: &stderr,
	}))
	assert.Equal(t, "approved the pull request: u\n", stderr.String())
	assert.Empty(t, stdout.String())
	assert.Equal(t, "abc", historyCommitFor(opts, "/r", request))
}

// parseRecords reads annotations in the output format.
func parseRecords(t *testing.T, text string) []annot.Annotation {
	t.Helper()
	records, err := annot.Parse(strings.NewReader(text))
	require.NoError(t, err)

	return records
}

// historyEntry is the file the review of ref is saved in.
func historyEntry(t *testing.T, opts options, workDir, ref string) string {
	t.Helper()
	// the file is found by saving a review into an empty history and moving the
	// path over, the directory name depends on the repository path only
	probe := session.New(t.TempDir())
	params := session.Params{Path: workDir, Ref: ref, Annotations: "## probe:1 (+)\nx\n"}
	probe.Save(params)
	entries, err := probe.List(params)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	dir, name := filepath.Split(entries[0].File)

	return filepath.Join(opts.Review.HistoryDir, filepath.Base(dir), name)
}
