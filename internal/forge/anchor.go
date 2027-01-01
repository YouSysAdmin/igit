package forge

import (
	"context"
	"fmt"
	"strings"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/patch"
)

// diffLines is the set of line numbers, per side, that a file's request diff
// shows, each with the index of its hunk. oldOfNew pairs a context line's new
// number with its old one, GitLab wants both for unchanged lines.
type diffLines struct {
	oldPath  string // name of the file at the merge base
	oldLines map[int]int
	newLines map[int]int
	oldOfNew map[int]int
}

// anchor turns annotations into a Plan: every file's diff is read once and
// each annotation is placed on it or reported in Outside. The per-file diffs
// come back too, for services that need more than a line and a side.
func anchor(ctx context.Context, run Runner, dir string, pr PullRequest, annots []annot.Annotation) (Plan, map[string]*diffLines, error) {
	a := &anchorer{
		run: run, dir: dir, pr: pr,
		renames:  newRenameTable(run, dir),
		diffs:    map[string]*diffLines{},
		baseMaps: map[string]*lineMap{},
	}

	var plan Plan
	for _, an := range annots {
		if an.Line == 0 {
			// the review endpoints anchor comments to lines only. a whole-file
			// note goes into the body with its path
			plan.Outside = append(plan.Outside, an)
			continue
		}

		dl, err := a.fileDiff(ctx, an.File)
		if err != nil {
			return Plan{}, nil, err
		}

		placed, ok := a.onMergeBase(ctx, an, dl.oldPath)
		if !ok {
			plan.Outside = append(plan.Outside, an)
			continue
		}

		c, ok := dl.comment(placed)
		if !ok {
			plan.Outside = append(plan.Outside, an)
			continue
		}

		plan.Comments = append(plan.Comments, c)
	}

	return plan, a.diffs, nil
}

// anchorer carries the per-plan memos, so N annotations of one file cost one
// diff.
type anchorer struct {
	run      Runner
	dir      string
	pr       PullRequest
	renames  *renameTable
	diffs    map[string]*diffLines
	baseMaps map[string]*lineMap // review base to merge base, nil when unreadable
}

// fileDiff reads the request's diff of one file, memoized. It is cut the way
// the services cut it: three lines of context, and hunks that do not merge
// over a gap whatever diff.interHunkContext says.
func (a *anchorer) fileDiff(ctx context.Context, path string) (*diffLines, error) {
	if dl, ok := a.diffs[path]; ok {
		return dl, nil
	}

	dl := &diffLines{
		oldPath:  a.renames.origin(ctx, a.pr.MergeBase, a.pr.HeadSHA, path),
		oldLines: map[int]int{}, newLines: map[int]int{}, oldOfNew: map[int]int{},
	}

	args := git.DiffArgs("-M", "-U3", "--inter-hunk-context=0", a.pr.MergeBase, a.pr.HeadSHA, "--", path)
	if dl.oldPath != path {
		args = append(args, dl.oldPath)
	}

	raw, err := a.run(ctx, a.dir, "git", "", args...)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", path, err)
	}

	if err := dl.read(raw); err != nil {
		return nil, fmt.Errorf("parse diff of %s: %w", path, err)
	}

	a.diffs[path] = dl

	return dl, nil
}

// read records the lines a unified diff shows.
func (dl *diffLines) read(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	p, err := patch.Parse(raw)
	if err != nil {
		return fmt.Errorf("read patch: %w", err)
	}

	for _, vl := range p.ViewLines() {
		switch vl.Kind { //nolint:exhaustive // header and hunk-header rows carry no line numbers
		case patch.KindContext:
			dl.oldLines[vl.OldNum] = vl.HunkIdx
			dl.newLines[vl.NewNum] = vl.HunkIdx
			dl.oldOfNew[vl.NewNum] = vl.OldNum
		case patch.KindAddition:
			dl.newLines[vl.NewNum] = vl.HunkIdx
		case patch.KindDeletion:
			dl.oldLines[vl.OldNum] = vl.HunkIdx
		}
	}

	return nil
}

// onMergeBase renumbers an annotation on a removed line. An incremental review
// shows the removal against the commit it starts from, the services anchor to
// the merge base. A line the merge base never had has no place there.
func (a *anchorer) onMergeBase(ctx context.Context, an annot.Annotation, oldPath string) (annot.Annotation, bool) {
	base := a.pr.ReviewBase
	if an.Type != "-" || base == "" || base == a.pr.MergeBase {
		return an, true
	}

	lm, done := a.baseMaps[an.File]
	if !done {
		shown := a.renames.origin(ctx, base, a.pr.HeadSHA, an.File)
		// an unreadable version is a file the merge base does not have
		lm, _ = readLineMap(ctx, a.run, a.dir, base, shown, a.pr.MergeBase, oldPath)
		a.baseMaps[an.File] = lm
	}

	if lm == nil {
		return annot.Annotation{}, false
	}

	line, ok := lm.forward(an.Line)
	if !ok {
		return annot.Annotation{}, false
	}

	an.Line = line
	if an.EndLine > 0 {
		// a lost end leaves the first line, as an end outside the diff does
		an.EndLine, _ = lm.forward(an.EndLine)
	}

	return an, true
}

// comment anchors one annotation: removed lines sit on the old side, added
// and context lines on the new side. A range has to stay inside one hunk, both
// services reject one that does not, so it collapses to its first line. a
// first line outside the diff cannot be posted.
func (dl *diffLines) comment(a annot.Annotation) (Comment, bool) {
	side, lines := "RIGHT", dl.newLines
	if a.Type == "-" {
		side, lines = "LEFT", dl.oldLines
	}

	hunk, ok := lines[a.Line]
	if !ok {
		return Comment{}, false
	}

	c := Comment{Path: a.File, Body: a.Comment, Line: a.Line, Side: side}
	if endHunk, shown := lines[a.EndLine]; shown && a.EndLine > a.Line && endHunk == hunk {
		c.StartLine, c.StartSide, c.Line = a.Line, side, a.EndLine
	}

	return c, true
}
