package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/overlay"
)

// handleMouse routes mouse events: the diff column is handed to the embedded
// review model (wheel scrolling with its debounce, clicks placing the cursor)
// with X shifted past the side pane. The side pane maps the wheel to cursor
// moves and a left click to row selection, as in review mode.
func (c *CommitModel) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if c.overlay.Active() {
		if c.overlay.Kind() == overlay.KindThemeSelect {
			// the theme selector belongs to the embedded review model. It composes
			// over the whole window, so the coordinates need no shift
			next, cmd := c.diff.handleOverlayMouse(msg)
			c.setDiff(next)

			return cmd
		}

		return c.handleOverlayOutcome(c.overlay.HandleMouse(msg))
	}

	if !c.ready {
		return nil
	}

	c.hint = ""
	sideW := c.sideWidth()
	if msg.X >= sideW {
		msg.X -= sideW
		if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress && c.diff.paneRowCount() > 0 {
			c.focus = focusDiff
		}

		next, cmd := c.diff.handleMouse(msg)
		c.setDiff(next)

		return cmd
	}

	if msg.Action != tea.MouseActionPress {
		return nil
	}

	switch msg.Button { //nolint:exhaustive // other buttons are ignored in the side pane
	case tea.MouseButtonWheelDown:
		return c.moveSide(keymap.ActionDown)
	case tea.MouseButtonWheelUp:
		return c.moveSide(keymap.ActionUp)
	case tea.MouseButtonLeft:
		return c.sideClick(msg.X, msg.Y)
	}

	return nil
}

// sideClick switches to the tab under the pointer or selects the list row under
// it: row 0 is the top border, then the tab strip and its spacer, so list rows
// start at y == 1+sideHeaderRows and are offset by the scroll position. The
// bottom border and the status bar lie past the visible rows and select nothing.
func (c *CommitModel) sideClick(x, y int) tea.Cmd {
	if y == 1 {
		return c.clickTab(x - 1) // the left border takes one column
	}

	row := y - (1 + sideHeaderRows)
	if row < 0 || row >= c.listRows() {
		return nil
	}

	l := c.activeList()
	if !l.SelectIndex(row + l.ScrollState().Offset) {
		return nil
	}

	c.focus = focusSide
	c.clearSelection()
	l.EnsureVisible(c.listRows())

	return c.loadSelected()
}

// clickTab opens the tab drawn at column x of the strip. A drilled-in entry
// shows its title there instead, which is not clickable.
func (c *CommitModel) clickTab(x int) tea.Cmd {
	if c.hist.detail != nil {
		return nil
	}

	for _, l := range c.tabLabels(c.sideWidth()) {
		if x >= l.from && x < l.to && l.target != c.tab {
			return c.switchTab(l.target)
		}
	}

	return nil
}
