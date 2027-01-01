package overlay

import (
	"cmp"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const (
	menuBorderPad = 4
	menuTop       = 2 // border and padding above the first item
	menuChrome    = 6 // border (2) + padding (2) + breathing room (2)
)

var menuSize = popupSize{margin: 10, minW: 24, maxW: 60}

// MenuItem is one selectable entry: Key is the shortcut rune (0 for none),
// ID is echoed back in the outcome.
type MenuItem struct {
	Key   rune
	Label string
	ID    string
}

// MenuSpec describes a small vertical menu popup.
type MenuSpec struct {
	Title string
	Items []MenuItem
}

type menuOverlay struct {
	ListNav

	spec MenuSpec
}

func (o *menuOverlay) open(spec MenuSpec) {
	o.spec = spec
	o.ListNav = ListNav{chrome: menuChrome, top: menuTop, height: o.height}
	o.reset(len(spec.Items))
}

// handleKey picks an item by shortcut or enter, moves with up/down, and closes
// on esc or the dismiss action.
func (o *menuOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	if action == keymap.ActionDismiss || msg.Type == tea.KeyEsc {
		return Outcome{Kind: OutcomeClosed}
	}

	pressed := keymap.LatinKey(msg.String())
	for _, it := range o.spec.Items {
		if it.Key != 0 && string(it.Key) == pressed {
			return Outcome{Kind: OutcomeMenuChosen, MenuChoice: it.ID}
		}
	}

	switch {
	case msg.Type == tea.KeyEnter:
		return o.chooseCurrent()
	case action == keymap.ActionDown || msg.Type == tea.KeyDown:
		o.moveCursorBy(1)
	case action == keymap.ActionUp || msg.Type == tea.KeyUp:
		o.moveCursorBy(-1)
	}

	return Outcome{Kind: OutcomeNone}
}

func (o *menuOverlay) chooseCurrent() Outcome {
	if len(o.spec.Items) == 0 {
		return Outcome{Kind: OutcomeNone}
	}

	return Outcome{Kind: OutcomeMenuChosen, MenuChoice: o.spec.Items[o.cursor].ID}
}

// handleMouse moves the cursor with the wheel. A left click on an item picks it.
func (o *menuOverlay) handleMouse(msg tea.MouseMsg) Outcome {
	if o.handleClick(msg) {
		return o.chooseCurrent()
	}

	o.handleWheel(msg)

	return Outcome{Kind: OutcomeNone}
}

func (o *menuOverlay) render(ctx RenderCtx, mgr *Manager) string {
	o.popupWidth = menuSize.width(ctx.Width)
	o.SetSize(len(o.spec.Items), ctx.Height)
	width := o.popupWidth - menuBorderPad

	first, last := o.Window()
	rows := make([]string, 0, last-first)
	for i := first; i < last; i++ {
		it := o.spec.Items[i]
		key := "   "
		if it.Key != 0 {
			key = "[" + string(it.Key) + "]"
		}

		line := ansi.Truncate(key+" "+it.Label, width, "…")
		if i == o.cursor {
			rows = append(rows, ctx.Resolver.Style(style.StyleKeyFileSelected).Render(style.PadRight(line, width)))

			continue
		}

		rows = append(rows, string(ctx.Resolver.Color(style.ColorKeyNormalFg))+line+string(style.ResetFg))
	}

	return mgr.frame(ctx, style.StyleKeyInfoBox, o.popupWidth, cmp.Or(o.spec.Title, "menu"), rows)
}
