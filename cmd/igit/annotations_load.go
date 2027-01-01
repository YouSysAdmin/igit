package main

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/tui"
)

// maxAnnotationsFileSize caps the bytes read from --annotations. Annotation
// files aggregate many records (LLM reviews, history exports) so 1 MiB is a
// generous practical ceiling. Anything larger almost certainly indicates the
// flag was pointed at the wrong file.
const maxAnnotationsFileSize = 1 << 20

// preloader places annotation records onto the diff under review and feeds them
// to the store.
type preloader struct {
	store              *annot.Store
	source             tui.DiffSource
	ref                string // the range annotations are anchored against
	viewRef            string // the displayed range of a request review, which an incremental one narrows
	staged             bool
	untrackedFn        func() ([]string, error)
	untrackedRenamesFn func([]string) ([]git.FileEntry, error)
	workDir            string
	warnOut            io.Writer

	origin string // where the records come from, for warnings, empty means --annotations
	fate   string // what becomes of a record that cannot be placed, empty means it is dropped
}

// diffRange is one range records are looked up in.
type diffRange struct {
	ref   string
	known map[string]git.ChangeStatus

	// renames maps a file's current path to its rename origin so the
	// per-file diff is rename-aware (matches the displayed minimal diff).
	renames map[string]string

	// lineCache memoises the (line, change-type) set per file so
	// repeated annotations on the same file do not re-fetch its diff.
	lineCache map[string]map[lineKey]struct{}
}

type lineKey struct {
	line int
	kind string
}

// loadFile parses the markdown file at path (same format as Store.FormatOutput)
// and loads its records.
func (p *preloader) loadFile(path string) error {
	records, err := readAnnotationsFile(path)
	if err != nil {
		return err
	}

	_, err = p.load(records)

	return err
}

// readAnnotationsFile rejects non-regular files (FIFO, device, anything that
// would block os.Open) and oversize inputs before parsing. The size guard
// runs first against info.Size() so we never start scanning a 100 MiB file
// just to reject it. io.LimitReader is layered on top as belt-and-braces in
// case the file grows between Stat and Open.
func readAnnotationsFile(path string) ([]annot.Annotation, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("open annotations file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("open annotations file: %s: not a regular file", path)
	}

	if info.Size() > maxAnnotationsFileSize {
		return nil, fmt.Errorf("annotations file %s exceeds %d bytes (got %d)", path, maxAnnotationsFileSize, info.Size())
	}

	f, err := os.Open(path) //nolint:gosec // user-supplied path is intentional
	if err != nil {
		return nil, fmt.Errorf("open annotations file: %w", err)
	}

	defer f.Close()

	records, err := annot.Parse(io.LimitReader(f, maxAnnotationsFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("parse annotations: %w", err)
	}

	return records, nil
}

// load feeds each record the diff can place through store.Add and returns the
// others, with a warning for each. File-level records (Line == 0) require only
// that the file be present in ChangedFiles. Line-scoped records require both the
// file and a matching DiffLine (same line number for the record's change type).
// Untracked files (surfaced in the UI via the show-untracked toggle) are folded
// in via untrackedFn so annotations saved against them round-trip.
func (p *preloader) load(records []annot.Annotation) (unplaced []annot.Annotation, err error) {
	refs := []string{p.ref}
	if p.viewRef != "" && p.viewRef != p.ref {
		refs = []string{p.viewRef, p.ref} // what is on screen decides first
	}

	ranges := make([]*diffRange, 0, len(refs))
	for _, ref := range refs {
		r, rerr := p.resolveRange(ref)
		if rerr != nil {
			return nil, rerr
		}

		ranges = append(ranges, r)
	}

	for _, a := range records {
		// Sanitize the comment text before it reaches Store.Add: the
		// preload source is user- or LLM-supplied and may carry stray
		// ANSI / CR-overwrite / C1 bytes that style.Renderer.AnnotationInline
		// wraps into the TUI verbatim. Mirrors git.SanitizeCommitText
		// usage on commit Author/Subject/Body.
		a.Comment = git.SanitizeCommitText(a.Comment)
		if placed, ok := p.place(ranges, a); ok {
			p.store.Add(placed)
			continue
		}

		unplaced = append(unplaced, a)
	}

	return unplaced, nil
}

// place finds the line a record belongs to, warning when there is none.
func (p *preloader) place(ranges []*diffRange, a annot.Annotation) (annot.Annotation, bool) {
	known := false
	for _, r := range ranges {
		status, ok := r.known[a.File]
		if !ok {
			continue
		}

		known = true
		if a.Line == 0 {
			return a, true
		}

		lines := p.lookupLineSet(r, a.File, status)
		for _, kind := range p.lineKinds(a.Type) {
			if _, ok := lines[lineKey{line: a.Line, kind: kind}]; ok {
				a.Type = kind

				return a, true
			}
		}
	}

	fate := cmp.Or(p.fate, "dropping annotation")
	if !known {
		p.warnf("file %q not in diff, %s\n", a.File, fate)
	} else {
		p.warnf("%s:%d (%s) not in diff, %s\n", a.File, a.Line, a.Type, fate)
	}

	return annot.Annotation{}, false
}

// lineKinds are the change types a record of the given type may match. A line of
// a pull request can be context in an incremental review and added in the full
// one: same file, same new line number, so the record follows it.
func (p *preloader) lineKinds(kind string) []string {
	const (
		added     = string(git.ChangeAdd)
		unchanged = string(git.ChangeContext)
	)
	switch {
	case p.viewRef == "":
	case kind == added:
		return []string{added, unchanged}
	case kind == unchanged:
		return []string{unchanged, added}
	}

	return []string{kind}
}

// resolveRange lists the files the preload accepts for a range: the visible file
// set of the session, plus untracked files regardless of the show-untracked
// toggle, plus the staged-only additions the UI falls back to when the
// unstaged set is empty. A file renamed since the annotations were written is
// keyed under its old path and is not found.
func (p *preloader) resolveRange(ref string) (*diffRange, error) {
	files, err := p.source.ChangedFiles(ref, p.staged)
	if err != nil {
		return nil, fmt.Errorf("resolve diff for annotation preload: %w", err)
	}

	known := make(map[string]git.ChangeStatus, len(files))
	r := &diffRange{ref: ref, known: known, renames: make(map[string]string), lineCache: make(map[string]map[lineKey]struct{})}
	for _, fe := range files {
		known[fe.Path] = fe.Status
		if fe.OldPath != "" {
			r.renames[fe.Path] = fe.OldPath
		}
	}

	if p.untrackedFn != nil {
		if ut, utErr := p.untrackedFn(); utErr != nil {
			p.warnf("list untracked files: %v\n", utErr)
		} else {
			for _, path := range ut {
				if _, ok := known[path]; !ok {
					known[path] = git.FileUntracked
				}
			}

			p.foldUntrackedRenames(ut, r)
		}
	}

	if ref != "" || p.staged || len(files) > 0 {
		return r, nil
	}

	stagedFiles, sErr := p.source.ChangedFiles("", true)
	if sErr != nil {
		p.warnf("resolve staged files: %v\n", sErr)

		return r, nil
	}

	for _, fe := range stagedFiles {
		if _, ok := known[fe.Path]; ok {
			continue
		}

		if fe.Status == git.FileAdded {
			known[fe.Path] = fe.Status
		}
	}

	return r, nil
}

// foldUntrackedRenames upgrades untracked files that are actually working-tree
// renames (plain `mv old new`, new still untracked) to FileRenamed, records the
// rename origin in r.renames, and drops the standalone deletion of the origin.
// This mirrors ui.detectUntrackedRenames + mergeUntrackedEntries so the preload's
// per-file diff matches the displayed rename-aware diff and annotations on removed
// or context lines round-trip. No-op unless a git detector is wired and the review
// is in unstaged working-tree mode (the only mode where new stays untracked).
func (p *preloader) foldUntrackedRenames(untracked []string, r *diffRange) {
	if p.untrackedRenamesFn == nil || r.ref != "" || p.staged {
		return
	}

	renames, err := p.untrackedRenamesFn(untracked)
	if err != nil {
		p.warnf("detect untracked renames: %v\n", err)

		return
	}

	for _, fe := range renames {
		r.known[fe.Path] = git.FileRenamed
		r.renames[fe.Path] = fe.OldPath
		delete(r.known, fe.OldPath)
	}
}

// lookupLineSet returns the cached line-set for file, fetching FileDiff on
// miss. Mirrors ui.resolveEmptyDiff: staged-only FileAdded entries retry with
// --cached when the request was unstaged, and FileUntracked entries are read
// from disk as all-added lines. Renamed files carry OldPath so the diff is
// rename-aware and its line keys match the displayed minimal diff.
func (p *preloader) lookupLineSet(r *diffRange, file string, status git.ChangeStatus) map[lineKey]struct{} {
	if lines, ok := r.lineCache[file]; ok {
		return lines
	}

	var (
		dl   []git.DiffLine
		err  error
		used string
	)
	switch {
	case status == git.FileUntracked && p.workDir != "":
		used = "read"
		dl, err = git.ReadFileAsAdded(filepath.Join(p.workDir, file))
	default:
		used = "diff"
		fileStaged := p.staged
		if !p.staged && r.ref == "" && status == git.FileAdded {
			fileStaged = true
		}

		dl, err = p.source.FileDiff(git.FileDiffRequest{Ref: r.ref, Path: file, OldPath: r.renames[file], Staged: fileStaged})
	}

	var lines map[lineKey]struct{}
	if err != nil {
		p.warnf("%s diff for %q: %v\n", used, file, err)
		lines = map[lineKey]struct{}{}
	} else {
		lines = buildLineSet(dl)
	}

	r.lineCache[file] = lines

	return lines
}

func (p *preloader) warnf(format string, args ...any) {
	_, _ = fmt.Fprintf(p.warnOut, "warning: "+cmp.Or(p.origin, "--annotations")+": "+format, args...)
}

// buildLineSet maps each renderable diff line to its (line-number, change-type)
// key. Mirrors Model.diffLineNum: removals key on OldNum, all other change
// types key on NewNum.
func buildLineSet(lines []git.DiffLine) map[lineKey]struct{} {
	out := make(map[lineKey]struct{}, len(lines))
	for _, dl := range lines {
		if dl.ChangeType == git.ChangeDivider {
			continue
		}

		var n int
		switch dl.ChangeType {
		case git.ChangeRemove:
			n = dl.OldNum
		default:
			n = dl.NewNum
		}

		if n == 0 {
			continue
		}

		out[lineKey{line: n, kind: string(dl.ChangeType)}] = struct{}{}
	}

	return out
}
