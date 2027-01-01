package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/forge"
	"github.com/yousysadmin/igit/internal/fsutil"
	"github.com/yousysadmin/igit/internal/session"
	"github.com/yousysadmin/igit/internal/tui"
)

type finalizeReq struct {
	opts          options
	annotations   []annot.Annotation
	unplaced      []annot.Annotation // saved annotations the current diff could not place, they stay in the history entry
	discarded     bool
	gitRoot       string
	workDir       string
	signaled      bool
	runErr        error              // why the TUI ended, nil for a quit
	sessionOutput string             // path chosen in-session via save-as, wins over every flag
	repoLabel     string             // session label for output-dir file naming
	request       forge.PullRequest  // the pull or merge request under review, zero otherwise
	restored      bool               // session continues a saved history entry
	submission    *tui.PRSubmission  // the review posted in the session, nil when there was none
	posted        []annot.Annotation // the annotations that went out with it
	stdout        io.Writer
	stderr        io.Writer
	now           func() time.Time // nil = time.Now
}

// finalize persists the review after p.Run() joins. A discarded review writes
// nothing. Every other ending saves the history first, a crashed TUI included:
// it is the safety net. The annotation output is handed over only after a quit.
func finalize(r finalizeReq) error {
	// a draft that was posted in part must not keep what the request carries
	if !r.discarded || r.submission != nil {
		r.saveHistory()
	}

	switch {
	case r.signaled:
		// a PTY hangup also surfaces a TUI error, which says nothing new
		return nil
	case r.runErr != nil:
		r.printSubmission()

		return fmt.Errorf("TUI error: %w", r.runErr)
	}

	defer r.printSubmission()
	if r.discarded {
		return nil
	}

	return writeAnnotationOutput(annotationOutputReq{
		opts:          r.opts,
		output:        formatAnnotations(r.annotations),
		sessionOutput: r.sessionOutput,
		repoLabel:     r.repoLabel,
		stdout:        r.stdout,
		stderr:        r.stderr,
		now:           r.now,
	})
}

// saveHistory records the annotations under the review scope. A session that
// ends without any leaves the history alone, unless it continued a saved entry
// or posted it: then the entry is cleared, so deleting every annotation is not
// forgotten. Posted annotations live on the request now and come back as remote
// comments, a local copy would show them twice and post them again with the
// next verdict.
func (r finalizeReq) saveHistory() {
	svc := historyService(r.opts)
	if svc == nil || (len(r.annotations) == 0 && !r.restored && r.submission == nil) {
		return
	}

	unposted := slices.DeleteFunc(slices.Clone(r.annotations), func(a annot.Annotation) bool {
		return slices.Contains(r.posted, a)
	})
	params := historyParams(histReq{
		opts: r.opts, gitRoot: r.gitRoot, workDir: r.workDir, request: r.request,
		annotations: formatAnnotations(slices.Concat(r.unplaced, unposted)), files: annotatedFiles(unposted),
	})
	svc.Save(params)
	if r.submission != nil {
		svc.MarkReviewed(params, r.request.HeadSHA)
	}
}

// printSubmission names the posted review on stderr.
func (r finalizeReq) printSubmission() {
	if r.submission != nil && r.stderr != nil {
		_, _ = fmt.Fprintln(r.stderr, prSubmissionNote(r.submission, r.request.Noun()))
	}
}

// formatAnnotations renders annotations the way a store writes them. Of two at
// the same place the later one wins.
func formatAnnotations(annots []annot.Annotation) string {
	store := annot.NewStore()
	for _, a := range annots {
		store.Add(a)
	}

	return store.FormatOutput()
}

func annotatedFiles(annots []annot.Annotation) []string {
	files := make([]string, 0, len(annots))
	for _, a := range annots {
		files = append(files, a.File)
	}

	slices.Sort(files)

	return slices.Compact(files)
}

type annotationOutputReq struct {
	opts          options
	output        string
	sessionOutput string
	repoLabel     string
	stdout        io.Writer
	stderr        io.Writer
	now           func() time.Time
}

// writeAnnotationOutput delivers the final annotation stream. Destination
// precedence: (1) a path chosen in-session with save-as, (2) --output, (3)
// --output-dir, which writes a timestamped file AND prints to stdout so
// pipelines keep working, (4) stdout only.
func writeAnnotationOutput(r annotationOutputReq) error {
	if r.output == "" {
		return nil
	}

	switch {
	case r.sessionOutput != "":
		if err := writeOutputFile(r.sessionOutput, r.output); err != nil {
			return err
		}

		return nil
	case r.opts.Review.Output != "":
		if err := writeOutputFile(r.opts.Review.Output, r.output); err != nil {
			return err
		}

		return nil
	case r.opts.Review.OutputDir != "":
		path := outputDirPath(r.opts.Review.OutputDir, r.repoLabel, r.now)
		if err := writeOutputFile(path, r.output); err != nil {
			return err
		}

		if r.stderr != nil {
			_, _ = fmt.Fprintf(r.stderr, "annotations saved to %s\n", path)
		}
	}

	if _, err := fmt.Fprint(r.stdout, r.output); err != nil {
		return fmt.Errorf("write output: %w", err)
	}

	return nil
}

// writeOutputFile writes content atomically, expanding ~ and creating the
// parent directory so a config-level output directory need not pre-exist.
func writeOutputFile(path, content string) error {
	if err := fsutil.SaveFile(path, []byte(content)); err != nil {
		return fmt.Errorf("write output: %w", err)
	}

	return nil
}

// outputPathFuncs builds the two closures the review model uses to name output
// files: defaultFn yields the --output-dir destination ("" when unset) and
// saveAsFn the save-as prompt prefill, which falls back to a timestamped file
// in the working directory.
func outputPathFuncs(opts options, repoLabel, workDir string) (defaultFn, saveAsFn func() string) {
	defaultFn = func() string {
		if opts.Review.OutputDir == "" {
			return ""
		}

		return outputDirPath(opts.Review.OutputDir, repoLabel, nil)
	}
	saveAsFn = func() string {
		if p := defaultFn(); p != "" {
			return p
		}

		return filepath.Join(workDir, session.OutputFileName(repoLabel, time.Now()))
	}

	return defaultFn, saveAsFn
}

// outputDirPath returns the timestamped file inside dir for this session.
func outputDirPath(dir, repoLabel string, now func() time.Time) string {
	if now == nil {
		now = time.Now
	}

	return filepath.Join(fsutil.ExpandHome(dir), session.OutputFileName(repoLabel, now()))
}
