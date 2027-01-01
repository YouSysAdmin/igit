package tui

import (
	"slices"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/tui/style"
)

// Helpers over the loaded diff rows that review mode and commit mode share.

// isChangeRow reports whether the row is an added or a removed line.
func isChangeRow(dl git.DiffLine) bool {
	return dl.ChangeType == git.ChangeAdd || dl.ChangeType == git.ChangeRemove
}

// changeBlock returns the contiguous run of added and removed rows around idx.
// ok is false when idx is not on a changed row.
func changeBlock(lines []git.DiffLine, idx int) (first, last int, ok bool) {
	if idx < 0 || idx >= len(lines) || !isChangeRow(lines[idx]) {
		return 0, 0, false
	}

	first, last = idx, idx
	for first > 0 && isChangeRow(lines[first-1]) {
		first--
	}

	for last+1 < len(lines) && isChangeRow(lines[last+1]) {
		last++
	}

	return first, last, true
}

// selectionRows returns the inclusive rows between anchor and cursor, whichever
// comes first, limited to the rows that exist. The cursor sits on -1 while it is
// on the file-level annotation. Without rows the range is empty: last < first.
func selectionRows(anchor, cursor, rows int) (first, last int) {
	first = max(min(anchor, cursor), 0)
	last = min(max(anchor, cursor), rows-1)

	return first, last
}

// displayText returns a row's content the way the pane paints it. Everything
// that measures, searches or marks the painted row works on this text and not
// on DiffLine.Content, which stays raw because stage marks, annotations and
// patches are computed from it. Control characters become visible glyphs, so a
// file cannot drive the terminal, and tabs become tabSpaces. The carriage return
// of a CRLF line ending is dropped.
func displayText(content, tabSpaces string) string {
	return strings.ReplaceAll(displayContent(content), "\t", tabSpaces)
}

// displayContent is displayText with the tabs left in place.
func displayContent(content string) string {
	return style.VisibleControls(strings.TrimSuffix(content, "\r"))
}

// displayRows returns the rows with the content the pane paints, tabs left in
// place. The input is returned as is when no row differs, which is the usual
// case, and never modified. The highlighter gets these rows: the escape
// sequences in its output are then all its own, and one input line cannot turn
// into two.
func displayRows(lines []git.DiffLine) []git.DiffLine {
	out := lines
	for i, dl := range lines {
		shown := displayContent(dl.Content)
		if shown == dl.Content {
			continue
		}

		if &out[0] == &lines[0] {
			out = slices.Clone(lines)
		}

		out[i].Content = shown
	}

	return out
}
