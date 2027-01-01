package overlay

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/tui/style"
)

// Layout of a popup with a filter line on top: border (1), top padding (1), the
// filter and a blank row, then the entries.
const (
	filterListTop    = 4
	filterListChrome = 10
)

// listFilter is the type-to-filter line of a list popup.
type listFilter struct {
	filter string
}

// handleFilterKey applies a key that edits the filter and reports whether the
// key was one. Plain printable text goes to the filter ahead of any action bound
// to it, otherwise a name holding that letter could not be typed. Keys with a
// modifier keep their actions.
func (f *listFilter) handleFilterKey(msg tea.KeyMsg) bool {
	switch msg.Type { //nolint:exhaustive // the remaining keys do not edit text
	case tea.KeyBackspace:
		if runes := []rune(f.filter); len(runes) > 0 {
			f.filter = string(runes[:len(runes)-1])

			return true
		}
	case tea.KeySpace:
		if !msg.Alt {
			f.filter += " "

			return true
		}
	case tea.KeyRunes:
		if msg.Alt || len(msg.Runes) == 0 || strings.ContainsFunc(string(msg.Runes), func(r rune) bool { return !unicode.IsPrint(r) }) {
			return false
		}

		f.filter += string(msg.Runes)

		return true
	}

	return false
}

// matches reports whether the filter lets name through, ignoring case.
func (f *listFilter) matches(name string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(f.filter))
}

// renderFilter draws the filter line for content width cells wide. A filter too
// long for it loses its start, the cursor stays in view.
func (f *listFilter) renderFilter(width int, resolver Resolver) string {
	if f.filter == "" {
		return "  " + string(resolver.Color(style.ColorKeyMutedFg)) + "type to filter..." + string(style.ResetFg)
	}

	shown := style.TruncateLeftToWidth(f.filter, max(width-3, 0)) // 2-cell indent and the cursor

	return "  " + shown + string(resolver.Color(style.ColorKeyAccentFg)) + "│" + string(style.ResetFg)
}

// noMatchesLine is what a filtered list shows when nothing is left.
func noMatchesLine(resolver Resolver) string {
	return string(resolver.Color(style.ColorKeyMutedFg)) + "  no matches" + string(style.ResetFg)
}
