package overlay

import (
	tea "github.com/charmbracelet/bubbletea"
)

// horizChromeCols is the border (1) and side padding (1) on each side of a list
// popup. A click on them selects nothing.
const horizChromeCols = 2

// ListNav is the cursor and the scroll window of a vertical list: the list
// popups embed it, and the standalone picker of the tui package drives one. The
// owner keeps the size current with SetSize, the cursor and the window then
// follow every move.
type ListNav struct {
	cursor     int
	offset     int // first visible row
	total      int // rows in the list
	height     int // last known terminal height
	chrome     int // terminal rows the popup spends on anything but the list
	top        int // popup row the list starts on, for clicks
	popupWidth int // last rendered popup width, for clicks
}

// NewListNav returns the navigation of a list that leaves chrome terminal rows
// for everything around it.
func NewListNav(chrome int) ListNav { return ListNav{chrome: chrome} }

// SetSize records the number of rows and the terminal height, then brings the
// cursor and the window back into range. Called before drawing, so a list that
// got shorter and a terminal that was resized both keep the cursor in view.
func (l *ListNav) SetSize(total, height int) {
	l.total, l.height = total, height
	l.moveTo(l.cursor)
}

// Cursor returns the selected row, 0 when the list is empty.
func (l *ListNav) Cursor() int { return l.cursor }

// Window returns the visible rows, last exclusive.
func (l *ListNav) Window() (first, last int) {
	return l.offset, min(l.offset+l.maxVisible(), l.total)
}

// MoveWrapping shifts the cursor by delta and goes around at the ends.
func (l *ListNav) MoveWrapping(delta int) {
	if l.total > 0 {
		l.moveTo((l.cursor + delta + l.total) % l.total)
	}
}

// reset puts the cursor on the first of total rows.
func (l *ListNav) reset(total int) {
	l.total, l.cursor, l.offset = total, 0, 0
}

// maxVisible is how many rows fit, at least one.
func (l *ListNav) maxVisible() int {
	return max(min(l.total, l.height-l.chrome), 1)
}

// moveTo puts the cursor on row idx, clamped to the list, and scrolls the window
// just enough to keep it in view.
func (l *ListNav) moveTo(idx int) {
	visible := l.maxVisible()
	l.cursor = max(min(idx, l.total-1), 0)
	l.offset = max(min(l.offset, l.total-visible), 0)
	l.offset = min(max(l.offset, l.cursor-visible+1), l.cursor)
}

// moveCursorBy shifts the cursor by delta, positive is down, and stops at the
// ends. It reports whether the cursor moved.
func (l *ListNav) moveCursorBy(delta int) bool {
	before := l.cursor
	l.moveTo(l.cursor + delta)

	return l.cursor != before
}

// handleWheel steps the cursor for a wheel press, one row a notch and half the
// visible page with shift. It reports whether the cursor moved.
func (l *ListNav) handleWheel(msg tea.MouseMsg) (moved bool) {
	step := 1
	if msg.Shift {
		step = max(l.maxVisible()/2, 1)
	}

	switch {
	case msg.Action != tea.MouseActionPress:
		return false
	case msg.Button == tea.MouseButtonWheelDown:
		return l.moveCursorBy(step)
	case msg.Button == tea.MouseButtonWheelUp:
		return l.moveCursorBy(-step)
	}

	return false
}

// handleClick selects the row under a left click and reports whether there was
// one. Coordinates are popup-local. The border, the padding and the rows above
// and below the list are not part of it, so a stray click picks nothing.
func (l *ListNav) handleClick(msg tea.MouseMsg) bool {
	if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return false
	}

	if msg.X < horizChromeCols || msg.X >= l.popupWidth-horizChromeCols {
		return false
	}

	first, last := l.Window()
	row := first + msg.Y - l.top
	if row < first || row >= last {
		return false
	}

	l.cursor = row

	return true
}
