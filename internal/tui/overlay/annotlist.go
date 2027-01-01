package overlay

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/textutil"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const (
	annotPopupBorderPad   = 4 // border (2) + padding (2) for content width
	annotPopupChromeLines = 6 // border (2) + padding (2) + breathing room (2)
	annotListTop          = 2 // border (1) + top padding (1)
)

var annotPopupSize = popupSize{margin: 10, minW: 20, maxW: 140}

type annotListOverlay struct {
	ListNav

	items []AnnotationItem
}

func (a *annotListOverlay) open(spec AnnotListSpec) {
	a.items = spec.Items
	a.ListNav = ListNav{chrome: annotPopupChromeLines, top: annotListTop, height: a.height}
	a.reset(len(a.items))
}

func (a *annotListOverlay) render(ctx RenderCtx, mgr *Manager) string {
	a.popupWidth = annotPopupSize.width(ctx.Width)
	a.SetSize(len(a.items), ctx.Height)
	contentWidth := a.popupWidth - annotPopupBorderPad

	var rows []string
	if len(a.items) == 0 {
		text := "no annotations"
		rows = append(rows, strings.Repeat(" ", max((contentWidth-lipgloss.Width(text))/2, 0))+text)
	}

	first, last := a.Window()
	for i := first; i < last; i++ {
		rows = append(rows, a.formatItem(a.items[i], contentWidth, i == a.cursor, ctx.Resolver))
	}

	return mgr.frame(ctx, style.StyleKeyAnnotListBorder, a.popupWidth, fmt.Sprintf("annotations (%d)", len(a.items)), rows)
}

func (a *annotListOverlay) formatItem(item AnnotationItem, width int, selected bool, resolver Resolver) string {
	where := " (file-level)"
	if item.Line != 0 {
		where = fmt.Sprintf(":%d (%s)", item.Line, item.ChangeType)
	}

	// the row is never wider than width: the file name gives way first, from the
	// left, and then the whole prefix
	name := style.SanitizeFilenameForDisplay(filepath.Base(item.File))
	room := max(width-2, 0) // 2 for the cursor prefix
	prefix := ansi.Truncate(style.TruncateLeftToWidth(name, max(room-lipgloss.Width(where), 1))+where, room, "…")

	prefixWidth := lipgloss.Width(prefix)
	commentSpace := width - prefixWidth - 4 // 2 for cursor prefix, 2 for gap

	var comment string
	if commentSpace > 3 && item.Comment != "" {
		// flatten newlines so multi-line comments render as a single row. A tab
		// would be measured as nothing and painted as four cells
		comment = strings.ReplaceAll(textutil.NormalizeNewlines(item.Comment), "\n", " ⏎ ")
		comment = style.VisibleControls(strings.ReplaceAll(comment, "\t", "    "))
		if lipgloss.Width(comment) > commentSpace {
			comment = ansi.Truncate(comment, commentSpace-3, "...")
		}
	}

	line := prefix
	if comment != "" {
		line = prefix + "  " + comment
	}

	if selected {
		return selectedRow(line, width, resolver)
	}

	var styledPrefix string
	switch item.ChangeType {
	case "+":
		styledPrefix = string(resolver.Color(style.ColorKeyAddLineFg)) + prefix + string(style.ResetFg)
	case "-":
		styledPrefix = string(resolver.Color(style.ColorKeyRemoveLineFg)) + prefix + string(style.ResetFg)
	default:
		styledPrefix = string(resolver.Color(style.ColorKeyMutedFg)) + prefix + string(style.ResetFg)
	}

	if comment != "" {
		return "  " + styledPrefix + "  " + comment
	}

	return "  " + styledPrefix
}

func (a *annotListOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	if action == keymap.ActionAnnotList {
		return Outcome{Kind: OutcomeClosed}
	}

	switch {
	case msg.Type == tea.KeyEnter:
		if len(a.items) == 0 {
			return Outcome{Kind: OutcomeClosed}
		}

		return a.chooseCurrent()

	case action == keymap.ActionDismiss || msg.Type == tea.KeyEsc:
		return Outcome{Kind: OutcomeClosed}
	}

	switch action {
	case keymap.ActionUp:
		a.moveCursorBy(-1)

		return Outcome{Kind: OutcomeNone}

	case keymap.ActionDown:
		a.moveCursorBy(1)

		return Outcome{Kind: OutcomeNone}

	default:
		return Outcome{Kind: OutcomeNone}
	}
}

// chooseCurrent jumps to the annotation under the cursor.
func (a *annotListOverlay) chooseCurrent() Outcome {
	return Outcome{Kind: OutcomeAnnotationChosen, AnnotationTarget: new(a.items[a.cursor].AnnotationTarget)}
}

// handleMouse steps the cursor with the wheel. A left click on an item jumps to
// it, same as pressing Enter.
func (a *annotListOverlay) handleMouse(msg tea.MouseMsg) Outcome {
	if a.handleClick(msg) {
		return a.chooseCurrent()
	}

	a.handleWheel(msg)

	return Outcome{Kind: OutcomeNone}
}
