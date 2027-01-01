package patch

import (
	"fmt"
	"strings"
)

// TransformOpts selects which lines of a patch to keep and how to rewrite its
// header.
type TransformOpts struct {
	// Reverse builds a patch for `git apply --reverse`. It changes how
	// unselected lines are treated when only part of a hunk is selected:
	// normally unselected '-' lines become context and unselected '+' lines are
	// dropped. In reverse, '+' lines become context and '-' lines are dropped.
	Reverse bool

	// FileNameOverride replaces the original header with "--- a/<name>" and
	// "+++ b/<name>", a plain modification of that file. Empty keeps the
	// original header with its mode, creation, deletion and rename lines.
	FileNameOverride string

	// IncludedLineIndices are the patch line indices (as returned by Lines) of
	// the changes to keep. Context and no-newline markers are handled
	// automatically.
	IncludedLineIndices []int
}

type transformer struct {
	patch    *Patch
	opts     TransformOpts
	included map[int]struct{}
}

func transform(p *Patch, opts TransformOpts) *Patch {
	included := make(map[int]struct{}, len(opts.IncludedLineIndices))
	for _, idx := range opts.IncludedLineIndices {
		included[idx] = struct{}{}
	}

	tr := &transformer{patch: p, opts: opts, included: included}

	return &Patch{header: tr.transformHeader(), hunks: tr.transformHunks()}
}

func (t *transformer) transformHeader() []string {
	if name := t.opts.FileNameOverride; name != "" {
		return []string{"--- " + quotePath("a/"+name), "+++ " + quotePath("b/"+name)}
	}

	return t.patch.header
}

// quotePath writes a header path the way git reads it back. A bare name ends at
// the first tab, so names with special characters are C-quoted.
func quotePath(path string) string {
	special := func(r rune) bool { return r <= ' ' || r == 0x7f || r == '"' || r == '\\' }
	if !strings.ContainsFunc(path, special) {
		return path
	}

	var b strings.Builder
	b.WriteByte('"')
	for i := range len(path) {
		switch c := path[i]; {
		case c == '"', c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ', c == 0x7f:
			fmt.Fprintf(&b, "\\%03o", c)
		default:
			b.WriteByte(c)
		}
	}

	b.WriteByte('"')

	return b.String()
}

func (t *transformer) transformHunks() []*Hunk {
	newHunks := make([]*Hunk, 0, len(t.patch.hunks))
	startOffset := 0
	for i, hunk := range t.patch.hunks {
		var formatted *Hunk
		startOffset, formatted = t.transformHunk(hunk, startOffset, t.patch.HunkStartIdx(i))
		if formatted.containsChanges() {
			newHunks = append(newHunks, formatted)
		}
	}

	return newHunks
}

func (t *transformer) transformHunk(hunk *Hunk, startOffset, firstLineIdx int) (int, *Hunk) {
	newLines := t.transformHunkLines(hunk, firstLineIdx)
	newNewStart, newStartOffset := transformHunkHeader(newLines, hunk.oldStart, startOffset)

	return newStartOffset, &Hunk{
		bodyLines:     newLines,
		oldStart:      hunk.oldStart,
		newStart:      newNewStart,
		headerContext: hunk.headerContext,
	}
}

// bodyLine is a changed or context line on its way through a transform. noEOL
// says it ends its file without a newline.
type bodyLine struct {
	kind  LineKind
	text  string // content without the leading marker
	noEOL bool
}

// transformHunkLines keeps the selected changes of one hunk and converts the
// unselected ones so the result still applies. Unselected old-file lines
// become context, buffered so they land after the selected additions of the
// same block, and flushed earlier when a selected addition must follow them.
func (t *transformer) transformHunkLines(hunk *Hunk, firstLineIdx int) []*Line {
	kept := []bodyLine{}
	pendingContext := []bodyLine{}
	sawUnselectedNewFileLine := false

	flush := func() {
		kept = append(kept, pendingContext...)
		pendingContext = pendingContext[:0]
	}

	for i, line := range hunk.bodyLines {
		if line.Kind == KindNoNewline || line.Kind == KindHeader {
			continue
		}

		next := i + 1
		current := bodyLine{
			kind: line.Kind, text: stripMarker(line.Content),
			noEOL: next < len(hunk.bodyLines) && hunk.bodyLines[next].Kind == KindNoNewline,
		}
		if line.Kind == KindContext {
			flush()
			sawUnselectedNewFileLine = false
			kept = append(kept, current)
			continue
		}

		_, selected := t.included[i+firstLineIdx+1] // +1 for the header line
		isOldFileLine := (line.Kind == KindDeletion) != t.opts.Reverse
		switch {
		case selected:
			// selected old-file lines flush first to keep old-file ordering. So
			// does a selected addition that follows skipped new-file lines.
			if isOldFileLine || sawUnselectedNewFileLine {
				flush()
			}

			kept = append(kept, current)
		case isOldFileLine:
			current.kind = KindContext
			pendingContext = append(pendingContext, current)
		default:
			sawUnselectedNewFileLine = true
		}
	}

	flush()

	return t.withNoNewlineMarkers(kept)
}

// withNoNewlineMarkers renders the lines and puts the no-newline markers back.
// The side the patch is applied to is a fact, its marker stays where it was. On
// the other side only the last line may lack a newline, so a line that is no
// longer last gets one: a context line is split into a removal and an addition.
func (t *transformer) withNoNewlineMarkers(body []bodyLine) []*Line {
	changedSide := KindAddition
	if t.opts.Reverse {
		changedSide = KindDeletion
	}

	last := -1
	for i, line := range body {
		if line.kind == KindContext || line.kind == changedSide {
			last = i
		}
	}

	out := make([]*Line, 0, len(body))
	emit := func(kind LineKind, text string, noEOL bool) {
		out = append(out, &Line{Kind: kind, Content: markerOf(kind) + text})
		if noEOL {
			out = append(out, &Line{Kind: KindNoNewline, Content: noNewlineMarker})
		}
	}
	for i, line := range body {
		switch {
		case !line.noEOL || i == last:
			emit(line.kind, line.text, line.noEOL)
		case line.kind == changedSide:
			emit(line.kind, line.text, false)
		case line.kind == KindContext:
			emit(KindDeletion, line.text, !t.opts.Reverse)
			emit(KindAddition, line.text, t.opts.Reverse)
		default:
			emit(line.kind, line.text, true)
		}
	}

	return out
}

// transformHunkHeader recomputes the new-file start of a hunk after its body
// changed, and returns the running offset for the following hunks.
func transformHunkHeader(body []*Line, oldStart, startOffset int) (newStart, nextOffset int) {
	oldLength := countKinds(body, KindContext, KindDeletion)
	newLength := countKinds(body, KindContext, KindAddition)

	// a hunk that goes from zero to positive length starts one line later. One
	// that goes from positive to zero length starts one line earlier.
	adjust := 0
	switch {
	case oldLength == 0:
		adjust = 1
	case newLength == 0:
		adjust = -1
	}

	newStart = oldStart + startOffset + adjust
	nextOffset = startOffset + newLength - oldLength

	return newStart, nextOffset
}
