package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/sidepane"
)

// listMotion maps a navigation action to the side list motion it stands for.
// page is the number of visible rows and count what the page motions move by.
// ok is false for any other action.
func listMotion(action keymap.Action, page int) (motion sidepane.Motion, count int, ok bool) {
	half := max(1, page/2)
	switch action {
	case keymap.ActionDown:
		return sidepane.MotionDown, 1, true
	case keymap.ActionUp:
		return sidepane.MotionUp, 1, true
	case keymap.ActionPageDown:
		return sidepane.MotionPageDown, page, true
	case keymap.ActionPageUp:
		return sidepane.MotionPageUp, page, true
	case keymap.ActionHalfPageDown:
		return sidepane.MotionPageDown, half, true
	case keymap.ActionHalfPageUp:
		return sidepane.MotionPageUp, half, true
	case keymap.ActionHome:
		return sidepane.MotionFirst, 1, true
	case keymap.ActionEnd:
		return sidepane.MotionLast, 1, true
	default:
		return sidepane.MotionUnknown, 0, false
	}
}

// moveSide moves the cursor of the list the side pane shows and loads the diff
// of the newly selected row. nil when the selection did not change.
func (c *CommitModel) moveSide(action keymap.Action) tea.Cmd {
	l := c.activeList()
	before, _ := l.Cursor()
	if motion, count, ok := listMotion(action, c.listRows()); ok {
		l.Move(motion, count)
	}

	l.EnsureVisible(c.listRows())
	after, ok := l.Cursor()
	if !ok || after.Key == before.Key {
		return nil
	}

	return c.loadSelected()
}

// loadSelected loads the diff behind the cursor of the active list.
func (c *CommitModel) loadSelected() tea.Cmd {
	if c.tab == tabFiles {
		return c.loadDiffForCursor()
	}

	return c.loadDiffForHistoryCursor()
}
