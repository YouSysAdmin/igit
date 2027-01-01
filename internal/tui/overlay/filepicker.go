package overlay

import (
	"fmt"
	"path/filepath"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const filePickerBorderPad = 4

var filePickerSize = popupSize{margin: 10, minW: 24, maxW: 80}

type filePickerOverlay struct {
	ListNav
	listFilter

	all     []string
	entries []string
}

func (f *filePickerOverlay) open(spec FilePickerSpec) {
	f.all = slices.Clone(spec.Paths)
	f.filter = ""
	f.ListNav = ListNav{chrome: filterListChrome, top: filterListTop, height: f.height}
	f.applyFilter()
	f.moveTo(slices.Index(f.entries, spec.ActivePath))
}

// applyFilter rebuilds the entries and puts the cursor on the first one.
func (f *filePickerOverlay) applyFilter() {
	f.entries = f.entries[:0]
	for _, path := range f.all {
		if f.matches(path) {
			f.entries = append(f.entries, path)
		}
	}

	f.reset(len(f.entries))
}

func (f *filePickerOverlay) render(ctx RenderCtx, mgr *Manager) string {
	f.popupWidth = filePickerSize.width(ctx.Width)
	f.SetSize(len(f.entries), ctx.Height)
	contentWidth := f.popupWidth - filePickerBorderPad

	rows := []string{f.renderFilter(contentWidth, ctx.Resolver), ""}
	if len(f.entries) == 0 {
		rows = append(rows, noMatchesLine(ctx.Resolver))
	}

	first, last := f.Window()
	for i := first; i < last; i++ {
		rows = append(rows, f.formatEntry(f.entries[i], contentWidth, i == f.cursor, ctx.Resolver))
	}

	title := fmt.Sprintf("files (%d)", len(f.all))
	if f.filter != "" {
		title = fmt.Sprintf("files (%d/%d)", len(f.entries), len(f.all))
	}

	return mgr.frame(ctx, style.StyleKeyFilePickerBox, f.popupWidth, title, rows)
}

func (f *filePickerOverlay) formatEntry(path string, width int, selected bool, resolver Resolver) string {
	clean := style.SanitizeFilenameForDisplay(path)
	display := f.truncateFilePath(clean, width-2)
	if selected {
		return selectedRow(display, width, resolver)
	}

	normal := string(resolver.Color(style.ColorKeyNormalFg))
	if normal == "" {
		return "  " + display
	}

	return "  " + normal + display + string(style.ResetFg)
}

// truncateFilePath trims from the directory side so the basename remains
// visible. If the basename alone is too wide, its rightmost cells are kept.
func (f *filePickerOverlay) truncateFilePath(path string, width int) string {
	if width <= 0 {
		return ""
	}

	if runewidth.StringWidth(path) <= width {
		return path
	}

	base := filepath.Base(path)
	candidate := "…/" + base
	if runewidth.StringWidth(candidate) <= width {
		return candidate
	}

	return style.TruncateLeftToWidth(base, width)
}

func (f *filePickerOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	if f.handleFilterKey(msg) {
		f.applyFilter()

		return Outcome{Kind: OutcomeNone}
	}

	switch action { //nolint:exhaustive // the other actions mean nothing here
	case keymap.ActionJumpFile:
		return Outcome{Kind: OutcomeClosed}
	case keymap.ActionUp:
		f.moveCursorBy(-1)

		return Outcome{Kind: OutcomeNone}
	case keymap.ActionDown:
		f.moveCursorBy(1)

		return Outcome{Kind: OutcomeNone}
	}

	switch msg.Type { //nolint:exhaustive // the remaining keys do nothing
	case tea.KeyEnter:
		return f.chooseCurrent()
	case tea.KeyEsc:
		if f.filter == "" {
			return Outcome{Kind: OutcomeClosed}
		}

		f.filter = ""
		f.applyFilter()
	}

	return Outcome{Kind: OutcomeNone}
}

func (f *filePickerOverlay) chooseCurrent() Outcome {
	if len(f.entries) == 0 {
		return Outcome{Kind: OutcomeNone}
	}

	return Outcome{Kind: OutcomeFileChosen, FileChoice: &FileChoice{Path: f.entries[f.cursor]}}
}

// handleMouse steps the cursor with the wheel. A left click on an entry picks it.
func (f *filePickerOverlay) handleMouse(msg tea.MouseMsg) Outcome {
	if f.handleClick(msg) {
		return f.chooseCurrent()
	}

	f.handleWheel(msg)

	return Outcome{Kind: OutcomeNone}
}
