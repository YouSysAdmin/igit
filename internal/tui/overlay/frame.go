package overlay

import (
	"strings"

	"github.com/yousysadmin/igit/internal/tui/style"
)

// popupSize says how wide a popup gets: the terminal less margin, kept between
// minW and maxW.
type popupSize struct {
	margin, minW, maxW int
}

// width returns the popup width for a terminal termWidth cells wide.
func (s popupSize) width(termWidth int) int {
	return max(min(termWidth-s.margin, s.maxW), s.minW)
}

// frame draws rows in the popup box of the given style, with title centered in
// the top border.
func (m *Manager) frame(ctx RenderCtx, box style.StyleKey, width int, title string, rows []string) string {
	return m.injectBorderTitle(ctx.Resolver.Style(box).Width(width).Render(strings.Join(rows, "\n")), " "+title+" ", edgeText(ctx, width))
}

// edgeText returns the border label settings every popup shares.
func edgeText(ctx RenderCtx, width int) borderEdgeText {
	return borderEdgeText{
		popupWidth: width,
		accentFg:   string(ctx.Resolver.Color(style.ColorKeyAccentFg)),
		paneBg:     string(ctx.Resolver.Color(style.ColorKeyDiffPaneBg)),
	}
}

// selectedRow draws text as the list row under the cursor, filled to width.
func selectedRow(text string, width int, resolver Resolver) string {
	return resolver.Style(style.StyleKeyFileSelected).Render(style.PadRight("> "+text, width))
}
