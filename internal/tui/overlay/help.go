package overlay

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const (
	helpHeightMargin     = 4 // leaves breathing room above and below the popup
	helpWidthMargin      = 4 // leaves breathing room left and right of the popup
	helpPopupChromeLines = 4 // border (2) + top/bottom padding (2)
	helpPopupBorderPad   = 6 // border (2) + padding-left/right (4)
	helpColumnGap        = 4 // spaces between the two columns
)

// helpTruncTail marks a row cut short by a terminal too narrow for it. The
// overlay has no horizontal scroll, so without the marker a clipped binding
// reads as the whole binding. Mirrors the vertical cue in scrollHint.
const helpTruncTail = "…"

type helpOverlay struct {
	// the scroller's viewport is not always usableHeight: an overflowing body
	// spends one row on the scroll hint. paging must step by exactly that many
	// rows, or every page boundary skips the row the hint displaced.
	scroller

	spec HelpSpec
}

// sectionBlock is one laid-out help section: a header line followed by
// key/description lines with the keys column padded to a common width.
type sectionBlock struct {
	lines []string
}

func (h *helpOverlay) open(spec HelpSpec) {
	h.spec = spec
	h.offset = 0
}

func (h *helpOverlay) render(ctx RenderCtx, _ *Manager) string {
	innerWidth := max(ctx.Width-helpWidthMargin-helpPopupBorderPad, 1)
	content := h.layout(h.buildBlocks(ctx.Resolver), innerWidth)

	// the hint costs a body row, so it is only affordable when there are at
	// least two: on a terminal down to the box's 5-row floor the bindings
	// themselves matter more than the cue to scroll.
	usable := h.usableHeight(ctx.Height)
	showHint := len(content) > usable && usable > 1
	viewportHeight := usable
	if showHint {
		viewportHeight = usable - 1
	}

	first, last := h.window(len(content), viewportHeight)

	// pad to the width of the whole body, not of the visible slice, so the box
	// keeps one size while scrolling instead of resizing under the cursor.
	bodyWidth := min(h.widest(content), innerWidth)

	visible := make([]string, 0, viewportHeight+1)
	for _, row := range content[first:last] {
		visible = append(visible, style.PadRight(row, bodyWidth))
	}

	if showHint {
		visible = append(visible, h.scrollHint(len(content), last, bodyWidth, ctx.Resolver))
	}

	boxStyle := ctx.Resolver.Style(style.StyleKeyHelpBox)

	return boxStyle.Render(strings.Join(visible, "\n"))
}

// buildBlocks turns each spec section into a block of rendered lines: a colored
// header followed by one line per binding, keys padded to the section's widest
// key string so descriptions line up.
func (h *helpOverlay) buildBlocks(resolver Resolver) []sectionBlock {
	reset, headerColor, keyColor := h.colors(resolver)

	blocks := make([]sectionBlock, 0, len(h.spec.Sections))
	for _, sec := range h.spec.Sections {
		var block sectionBlock
		block.lines = append(block.lines, headerColor+sec.Title+reset)

		maxW := 0
		for _, e := range sec.Entries {
			maxW = max(maxW, lipgloss.Width(e.Keys))
		}

		for _, e := range sec.Entries {
			keys := style.PadRight(keyColor+e.Keys+reset, maxW)
			block.lines = append(block.lines, "  "+keys+"  "+e.Description)
		}

		blocks = append(blocks, block)
	}

	return blocks
}

// layout arranges the blocks into popup body rows. Two columns are preferred
// because they roughly halve the height, but they need close to twice the
// width, so a terminal too narrow for them falls back to a single column -
// which is taller and scrolls rather than being cut off at the right edge.
// Rows still wider than innerWidth after that (a very narrow terminal) are
// truncated with a marker, since the popup must never be wider than the screen.
func (h *helpOverlay) layout(blocks []sectionBlock, innerWidth int) []string {
	rows := h.twoColumnRows(blocks)
	if h.widest(rows) > innerWidth {
		rows = h.singleColumnRows(blocks)
	}

	for i, row := range rows {
		if lipgloss.Width(row) > innerWidth {
			rows[i] = ansi.Truncate(row, innerWidth, helpTruncTail)
		}
	}

	return rows
}

// singleColumnRows stacks the blocks vertically, separated by a blank line.
func (h *helpOverlay) singleColumnRows(blocks []sectionBlock) []string {
	var out []string
	for i, b := range blocks {
		if i > 0 {
			out = append(out, "")
		}

		out = append(out, b.lines...)
	}

	return out
}

// twoColumnRows splits the blocks into two side-by-side columns at the halfway
// point of the total line count, padding the left column to a common width so
// the right column starts on the same screen column for every row.
func (h *helpOverlay) twoColumnRows(blocks []sectionBlock) []string {
	totalLines := 0
	for _, b := range blocks {
		totalLines += len(b.lines) + 1
	}

	var leftBlocks, rightBlocks []sectionBlock
	leftLines, half := 0, totalLines/2
	for _, b := range blocks {
		if leftLines < half {
			leftBlocks = append(leftBlocks, b)
			leftLines += len(b.lines) + 1
			continue
		}

		rightBlocks = append(rightBlocks, b)
	}

	left := h.singleColumnRows(leftBlocks)
	right := h.singleColumnRows(rightBlocks)
	leftWidth := h.widest(left)

	maxRows := max(len(left), len(right))
	rows := make([]string, 0, maxRows)
	for i := range maxRows {
		l := ""
		if i < len(left) {
			l = left[i]
		}

		row := style.PadRight(l, leftWidth)
		if i < len(right) {
			row += strings.Repeat(" ", helpColumnGap) + right[i]
		}

		rows = append(rows, row)
	}

	return rows
}

// usableHeight returns how many body rows fit inside the popup box.
func (h *helpOverlay) usableHeight(termHeight int) int {
	return max(termHeight-helpHeightMargin-helpPopupChromeLines, 1)
}

// widest returns the visual width of the longest line.
func (h *helpOverlay) widest(lines []string) int {
	w := 0
	for _, line := range lines {
		if x := lipgloss.Width(line); x > w {
			w = x
		}
	}

	return w
}

// scrollHint renders the muted footer row shown when the body does not fit.
// It is the only cue that more bindings exist past the fold, so it carries the
// position as well as the keys - without it a clipped section reads as missing.
func (h *helpOverlay) scrollHint(total, end, bodyWidth int, resolver Resolver) string {
	text := fmt.Sprintf("↑/↓ scroll · %d-%d of %d", h.offset+1, end, total)
	pad := max((bodyWidth-lipgloss.Width(text))/2, 0)
	hint := strings.Repeat(" ", pad) + string(resolver.Color(style.ColorKeyMutedFg)) + text + string(style.ResetFg)
	if lipgloss.Width(hint) > bodyWidth {
		return ansi.Truncate(hint, bodyWidth, helpTruncTail)
	}

	return style.PadRight(hint, bodyWidth)
}

// handleKey dispatches overlay keys: navigation updates offset, dismissal keys
// close the overlay. offset is clamped on the next render.
func (h *helpOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	if action == keymap.ActionHelp || action == keymap.ActionDismiss || msg.Type == tea.KeyEsc {
		return Outcome{Kind: OutcomeClosed}
	}

	h.handleScrollKey(msg, action)

	return Outcome{Kind: OutcomeNone}
}

// colors returns ANSI color sequences for help overlay rendering.
func (h *helpOverlay) colors(resolver Resolver) (reset, header, key string) {
	return string(style.ResetFg), string(resolver.Color(style.ColorKeyAccentFg)),
		string(resolver.Color(style.ColorKeyAnnotationFg))
}
