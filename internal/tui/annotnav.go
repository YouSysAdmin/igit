package tui

import (
	"cmp"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/tui/overlay"
)

// handleAnnotNav jumps to the next or previous annotation across files, in
// the order of the @ popup, and does nothing at the boundaries. A target that
// cannot be displayed (filtered out of the tree, or missing from the loaded
// diff in compact mode) is skipped and the walk continues in the same
// direction, examining each annotation at most once.
//
// Several entries can share one row, and a request comment may number its line
// on the other side of the diff. Entries on the cursor's own row are passed
// over, so every press moves.
func (m Model) handleAnnotNav(forward bool) (tea.Model, tea.Cmd) {
	stops := m.annotStops()
	if len(stops) == 0 {
		return m, nil
	}

	flat := make([]annotListItem, len(stops))
	for i, s := range stops {
		flat[i] = s.annotListItem
	}

	step := 1
	if !forward {
		step = -1
	}

	for idx := startingFlatIndex(flat, m.currentAnnotKey(), forward); idx >= 0 && idx < len(stops); idx += step {
		if stops[idx].onRow && stops[idx].row == m.nav.diffCursor {
			continue
		}

		if nextModel, cmd, jumped := m.tryJumpToAnnotationTarget(&stops[idx].target); jumped {
			return nextModel, cmd
		}
	}

	return m, nil
}

// annotStop is one entry of the }/{ walk. The embedded item is placed by the
// line its row displays, target is what the jump is asked for.
type annotStop struct {
	annotListItem

	target overlay.AnnotationTarget
	row    int  // diff row in the loaded file, -1 for the file row
	onRow  bool // the entry belongs to the loaded file and its row is known
}

// annotStops lists the entries of the @ popup for the }/{ walk. Entries of the
// loaded file are placed by the row they are drawn under: a request comment on
// the old side numbers its line there, and ordering it by that number among the
// new side's rows would send the walk back and forth.
func (m Model) annotStops() []annotStop {
	items := m.buildAnnotListItems()
	stops := make([]annotStop, len(items))
	for i, it := range items {
		stops[i] = annotStop{annotListItem: it, target: it.target()}
		if it.File != m.file.name {
			continue
		}

		row, ok := m.jumpRow(annotJump{Annotation: it.Annotation, side: it.side})
		if !ok {
			continue
		}

		stops[i].row, stops[i].onRow = row, true
		if row < 0 {
			stops[i].Line, stops[i].Type = 0, ""
			continue
		}

		dl := m.file.lines[row]
		stops[i].Line, stops[i].Type = m.diffLineNum(dl), string(dl.ChangeType)
	}

	slices.SortStableFunc(stops, func(a, b annotStop) int {
		return cmp.Or(compareAnnotPos(a.File, a.Line, b.File, b.Line), cmp.Compare(a.row, b.row))
	})

	return stops
}

// cursorAnnotKey is the cursor's position in annotation space. onAnnot is
// true when the cursor's diff position matches an annotation or a request
// comment (file, line, AND type), regardless of whether the cursor visually sits
// on the diff line or on the annotation comment sub-row - both point to
// the same annotation. In that case navigation steps by index in the flat
// list, otherwise it uses an insertion-point fallback.
type cursorAnnotKey struct {
	file    string
	line    int
	typ     string
	onAnnot bool
}

// currentAnnotKey returns the cursor position in annotation space. The
// file-level row maps to line 0, an out-of-range cursor to line -1 so every
// annotation of the file counts as later, and a divider row inherits the
// position of the nearest line above it (or -1 when there is none).
func (m Model) currentAnnotKey() cursorAnnotKey {
	file := m.file.name
	if m.nav.diffCursor == -1 {
		return cursorAnnotKey{file: file, line: 0, typ: "", onAnnot: m.hasFileRow()}
	}

	if m.nav.diffCursor < 0 || m.nav.diffCursor >= len(m.file.lines) {
		return cursorAnnotKey{file: file, line: -1, typ: "", onAnnot: false}
	}

	dl := m.file.lines[m.nav.diffCursor]
	if dl.ChangeType == git.ChangeDivider {
		return m.dividerAnnotKey(file)
	}

	line := m.diffLineNum(dl)
	typ := string(dl.ChangeType)
	onAnnot := m.store.Has(file, line, typ) || len(m.remoteByKey[m.annotationKey(line, typ)]) > 0

	return cursorAnnotKey{file: file, line: line, typ: typ, onAnnot: onAnnot}
}

// dividerAnnotKey returns the cursor's annotation-space key when the cursor
// sits on a ChangeDivider row. Walks back to the nearest preceding
// non-divider line and uses its line number, so forward navigation from a
// middle/trailing divider reaches the next annotation strictly after the
// divider's logical position rather than re-entering at the file-level
// annotation. A leading divider (no prior non-divider line) falls back to
// line=-1 so the file-level annotation stays reachable.
func (m Model) dividerAnnotKey(file string) cursorAnnotKey {
	for i := m.nav.diffCursor - 1; i >= 0; i-- {
		prev := m.file.lines[i]
		if prev.ChangeType == git.ChangeDivider {
			continue
		}

		return cursorAnnotKey{file: file, line: m.diffLineNum(prev), typ: string(prev.ChangeType), onAnnot: false}
	}

	return cursorAnnotKey{file: file, line: -1, typ: "", onAnnot: false}
}

// startingFlatIndex returns the index in flat from which the walker should
// begin attempting jumps. Forward: first index strictly after the cursor,
// or one past an exact-match index. Backward: mirror. Returns an
// out-of-range index (-1 or len(flat)) when the cursor is at the
// corresponding boundary - the loop exits immediately in that case.
func startingFlatIndex(flat []annotListItem, cur cursorAnnotKey, forward bool) int {
	if idx, ok := exactAnnotIndex(flat, cur); ok {
		if forward {
			return idx + 1
		}

		return idx - 1
	}

	insIdx := annotInsertionPoint(flat, cur)
	if forward {
		return insIdx
	}

	return insIdx - 1
}

// exactAnnotIndex returns the flat-list index of an annotation that exactly
// matches the cursor (file, line, type). When cur.onAnnot is false it
// short-circuits without scanning. ok=false means "use insertion-point
// fallback instead."
func exactAnnotIndex(flat []annotListItem, cur cursorAnnotKey) (int, bool) {
	if !cur.onAnnot {
		return 0, false
	}

	for i, a := range flat {
		if a.File == cur.file && a.Line == cur.line && a.Type == cur.typ {
			return i, true
		}
	}

	return 0, false
}

// annotInsertionPoint returns the index where the cursor would be inserted
// in the flat list under (file, line) ordering - i.e. the index of the
// first annotation strictly after the cursor, or len(flat) if all entries
// are at or before the cursor.
func annotInsertionPoint(flat []annotListItem, cur cursorAnnotKey) int {
	for i, a := range flat {
		if compareAnnotPos(a.File, a.Line, cur.file, cur.line) > 0 {
			return i
		}
	}

	return len(flat)
}

// compareAnnotPos compares two (file, line) annotation positions using the
// same ordering as the flat annotation list: alphabetical by file, then
// ascending by line within a file. Returns -1, 0, or 1.
func compareAnnotPos(aFile string, aLine int, bFile string, bLine int) int {
	return cmp.Or(cmp.Compare(aFile, bFile), cmp.Compare(aLine, bLine))
}
