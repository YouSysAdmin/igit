package overlay

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/keymap"
)

// scrollEndSentinel is a large offset value that render clamps to the last page.
const scrollEndSentinel = 1 << 30

// WheelStep is the offset delta applied per plain wheel notch inside overlay
// popups. Exported so the tui package can reuse the same constant for diff-pane wheel
// scrolling - keeps the feel consistent across overlay and non-overlay panes.
const WheelStep = 3

// scroller is the scroll position of a popup whose body can be taller than the
// terminal. The keys only move offset, the next render clamps it: the body is
// laid out there, so only then is its length known.
type scroller struct {
	offset   int
	viewport int // body rows of the last render, the step of a full page
}

// page is the scroll step of a full page.
func (s *scroller) page() int { return max(s.viewport, 1) }

// window clamps the offset for a body of total rows shown viewport at a time and
// returns the visible rows, last exclusive.
func (s *scroller) window(total, viewport int) (first, last int) {
	s.viewport = viewport
	s.offset = max(min(s.offset, total-viewport), 0)

	return s.offset, min(s.offset+viewport, total)
}

// scrollBy moves the offset by delta rows, positive is down.
func (s *scroller) scrollBy(delta int) {
	s.offset = max(s.offset+delta, 0)
}

// handleScrollKey runs the navigation actions, the arrow keys, and the less-style
// g and G that need no binding. It reports whether the key was one of them.
func (s *scroller) handleScrollKey(msg tea.KeyMsg, action keymap.Action) bool {
	half := max(s.page()/2, 1)
	switch {
	case action == keymap.ActionDown:
		s.scrollBy(1)
	case action == keymap.ActionUp:
		s.scrollBy(-1)
	case action == keymap.ActionPageDown:
		s.scrollBy(s.page())
	case action == keymap.ActionPageUp:
		s.scrollBy(-s.page())
	case action == keymap.ActionHalfPageDown:
		s.scrollBy(half)
	case action == keymap.ActionHalfPageUp:
		s.scrollBy(-half)
	case action == keymap.ActionHome || keymap.LatinKey(msg.String()) == "g":
		s.offset = 0
	case action == keymap.ActionEnd || keymap.LatinKey(msg.String()) == "G":
		s.offset = scrollEndSentinel
	case msg.Type == tea.KeyDown:
		s.scrollBy(1)
	case msg.Type == tea.KeyUp:
		s.scrollBy(-1)
	default:
		return false
	}

	return true
}

// handleMouse scrolls with the wheel, WheelStep rows a notch and half a page with
// shift. Everything else is swallowed so it does not reach the panes underneath.
func (s *scroller) handleMouse(msg tea.MouseMsg) Outcome {
	step := WheelStep
	if msg.Shift {
		step = max(s.page()/2, 1)
	}

	switch {
	case msg.Action != tea.MouseActionPress:
	case msg.Button == tea.MouseButtonWheelDown:
		s.scrollBy(step)
	case msg.Button == tea.MouseButtonWheelUp:
		s.scrollBy(-step)
	}

	return Outcome{Kind: OutcomeNone}
}
