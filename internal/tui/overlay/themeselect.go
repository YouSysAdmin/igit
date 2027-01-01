package overlay

import (
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const themePopupBorderPad = 4 // border (2) + padding (2) for content width

var themePopupSize = popupSize{margin: 10, minW: 20, maxW: 50}

type themeSelectOverlay struct {
	ListNav
	listFilter

	all               []ThemeItem
	entries           []ThemeItem
	lastPreviewedName string
}

func (t *themeSelectOverlay) open(spec ThemeSelectSpec) {
	t.all = spec.Items
	t.filter = ""
	t.lastPreviewedName = ""
	t.ListNav = ListNav{chrome: filterListChrome, top: filterListTop, height: t.height}
	t.applyFilter()
	t.moveTo(slices.IndexFunc(t.entries, func(item ThemeItem) bool { return item.Name == spec.ActiveName }))
}

// applyFilter rebuilds the entries and puts the cursor on the first one.
func (t *themeSelectOverlay) applyFilter() {
	t.entries = make([]ThemeItem, 0, len(t.all))
	for _, item := range t.all {
		if t.matches(item.Name) {
			t.entries = append(t.entries, item)
		}
	}

	t.reset(len(t.entries))
}

func (t *themeSelectOverlay) render(ctx RenderCtx, mgr *Manager) string {
	t.popupWidth = themePopupSize.width(ctx.Width)
	t.SetSize(len(t.entries), ctx.Height)
	contentWidth := t.popupWidth - themePopupBorderPad

	rows := []string{t.renderFilter(contentWidth, ctx.Resolver), ""}
	if len(t.entries) == 0 {
		rows = append(rows, noMatchesLine(ctx.Resolver))
	}

	first, last := t.Window()
	for i := first; i < last; i++ {
		rows = append(rows, t.formatEntry(t.entries[i], contentWidth, i == t.cursor, ctx.Resolver))
	}

	title := fmt.Sprintf("themes (%d)", len(t.all))
	if t.filter != "" {
		title = fmt.Sprintf("themes (%d/%d)", len(t.entries), len(t.all))
	}

	return mgr.frame(ctx, style.StyleKeyThemeSelectBox, t.popupWidth, title, rows)
}

func (t *themeSelectOverlay) formatEntry(item ThemeItem, width int, selected bool, resolver Resolver) string {
	var swatch string
	var resetAfterSwatch string
	if selected {
		resetAfterSwatch = string(resolver.Color(style.ColorKeySelectedFg))
	}

	switch {
	case item.Local:
		swatch = swatchText(string(resolver.Color(style.ColorKeyMutedFg)), "◇", resetAfterSwatch)
	case item.AccentColor != "":
		swatch = swatchText(style.AnsiFg(item.AccentColor), "■", resetAfterSwatch)
	default:
		swatch = "■"
	}

	nameMaxWidth := width - 6
	name := item.Name
	if runewidth.StringWidth(name) > nameMaxWidth {
		name = runewidth.Truncate(name, nameMaxWidth, "…")
	}

	if selected {
		return selectedRow(swatch+" "+name, width, resolver)
	}

	// wrap the name in raw normal-fg ANSI: the swatch resets fg after rendering
	// its own colored glyph, so name would otherwise inherit terminal default fg
	// and render invisibly on a session whose default fg matches the theme's
	// pane background (e.g. light kitty session on a light theme).
	normal := string(resolver.Color(style.ColorKeyNormalFg))
	if normal == "" {
		return "  " + swatch + " " + name
	}

	return "  " + swatch + " " + normal + name + string(style.ResetFg)
}

func (t *themeSelectOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	// the key that opened the popup closes it again, until there is a filter: a
	// theme name can hold that letter too
	if action == keymap.ActionThemeSelect && t.filter == "" {
		return Outcome{Kind: OutcomeThemeCanceled}
	}

	if t.handleFilterKey(msg) {
		t.applyFilter()

		return t.previewOutcome()
	}

	switch msg.Type { //nolint:exhaustive // the remaining keys do nothing
	case tea.KeyEnter:
		if len(t.entries) == 0 {
			t.filter = ""

			return Outcome{Kind: OutcomeThemeCanceled}
		}

		return t.confirmCurrent()
	case tea.KeyEsc:
		if t.filter == "" {
			return Outcome{Kind: OutcomeThemeCanceled}
		}

		t.filter = ""
		t.applyFilter()

		return t.previewOutcome()
	case tea.KeyUp:
		return t.step(-1)
	case tea.KeyDown:
		return t.step(1)
	}

	return Outcome{Kind: OutcomeNone}
}

// step moves the cursor and previews the theme it lands on.
func (t *themeSelectOverlay) step(delta int) Outcome {
	if !t.moveCursorBy(delta) {
		return Outcome{Kind: OutcomeNone}
	}

	return t.previewOutcome()
}

func (t *themeSelectOverlay) confirmCurrent() Outcome {
	return Outcome{Kind: OutcomeThemeConfirmed, ThemeChoice: &ThemeChoice{Name: t.entries[t.cursor].Name}}
}

// handleMouse steps the cursor with the wheel and previews the theme it lands
// on. A left click on an entry confirms it, same as pressing Enter. The name
// counts as previewed then, so an arrow key back to it emits nothing.
func (t *themeSelectOverlay) handleMouse(msg tea.MouseMsg) Outcome {
	if t.handleClick(msg) {
		t.lastPreviewedName = t.entries[t.cursor].Name

		return t.confirmCurrent()
	}

	if t.handleWheel(msg) {
		return t.previewOutcome()
	}

	return Outcome{Kind: OutcomeNone}
}

// previewOutcome returns a theme preview outcome with dedup - if the current
// entry name matches lastPreviewedName, returns OutcomeNone instead.
func (t *themeSelectOverlay) previewOutcome() Outcome {
	if len(t.entries) == 0 {
		t.lastPreviewedName = ""

		return Outcome{Kind: OutcomeNone}
	}

	name := t.entries[t.cursor].Name
	if name == t.lastPreviewedName {
		return Outcome{Kind: OutcomeNone}
	}

	t.lastPreviewedName = name

	return Outcome{Kind: OutcomeThemePreview, ThemeChoice: &ThemeChoice{Name: name}}
}

// swatchText renders text with the given ANSI fg sequence and resets afterward.
func swatchText(fg, text, resetAfter string) string {
	if fg == "" {
		return text
	}

	reset := string(style.ResetFg)
	if resetAfter != "" {
		reset = resetAfter
	}

	return fg + text + reset
}
