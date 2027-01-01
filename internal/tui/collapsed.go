package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/tui/style"
	"github.com/yousysadmin/igit/internal/tui/worddiff"
)

// collapsedState holds the state for collapsed diff view mode.
// collapsed mode shows the final text with color markers on changed lines,
// hiding removed lines unless their hunk is explicitly expanded.
type collapsedState struct {
	enabled       bool         // true when viewing collapsed diff (final text only)
	expandedHunks map[int]bool // hunks expanded inline, key = diffLines start index from findHunks()
}

// renderCollapsedDiff renders the collapsed diff view showing only final text.
// Removed lines are hidden unless their hunk is expanded. added lines are styled
// as "modified" (amber ~) when paired with removes, or "pure add" (green +) otherwise.
func (m Model) renderCollapsedDiff() string {
	m.search.matchSet = m.buildSearchMatchSet()

	dec := m.decorations()
	hunks := m.findHunks()
	modifiedSet := m.buildModifiedSet(hunks)

	var b strings.Builder
	m.renderFileAnnotationHeader(&b, dec)
	m.renderCache.rebase(m.globalRenderKey(dec), len(m.file.lines))
	b.Grow(m.renderCache.lastLen)

	hasVisibleContent := false
	for i, dl := range m.file.lines {
		if m.isCollapsedHidden(i, hunks) {
			continue
		}

		hasVisibleContent = true

		flags := m.lineRenderFlags(i, dec)
		flags.kind = m.collapsedRowKind(i, hunks, modifiedSet)
		if block, ok := m.renderCache.get(i, flags); ok {
			b.WriteString(block)

			continue
		}

		var row strings.Builder
		switch flags.kind {
		case rowDeletePlaceholder:
			m.renderDeletePlaceholder(&row, i, i, dec)
		case rowCollapsedAdd, rowCollapsedModify:
			m.renderCollapsedAddLine(&row, i, dl, flags.kind == rowCollapsedModify, dec)
		case rowPlain:
			m.renderDiffLine(&row, i, dl, dec)
		}

		if flags.kind != rowDeletePlaceholder { // synthetic, it has no line to annotate
			m.renderAnnotationOrInput(&row, i, dec)
		}

		m.renderCache.put(i, flags, row.String())
		b.WriteString(row.String())
	}

	if !hasVisibleContent {
		b.WriteString("  (file deleted)\n")
	}

	m.renderCache.lastLen = b.Len()

	return b.String()
}

// collapsedRowKind returns how collapsed mode draws the visible row idx. Context,
// dividers and the rows of an expanded hunk look the same as in expanded mode.
func (m Model) collapsedRowKind(idx int, hunks []int, modified map[int]bool) rowKind {
	switch {
	case m.isDeleteOnlyPlaceholder(idx, hunks):
		return rowDeletePlaceholder
	case m.file.lines[idx].ChangeType != git.ChangeAdd || m.modes.collapsed.expandedHunks[m.hunkStartFor(idx, hunks)]:
		return rowPlain
	case modified[idx]:
		return rowCollapsedModify
	}

	return rowCollapsedAdd
}

// maxRenderedContentWidth returns the widest display width among the rows the diff pane
// currently renders, measured on the same content applyHorizontalScroll cuts (change prefix
// plus tab-expanded text, gutters excluded). It asks the same visibility questions as
// renderCollapsedDiff above, so the scroll bound cannot exceed the visible document.
// Returns 0 when no file is loaded.
func (m Model) maxRenderedContentWidth() int {
	if len(m.file.lineWidths) == 0 {
		return 0
	}

	if !m.modes.collapsed.enabled {
		return slices.Max(m.file.lineWidths)
	}

	hunks := m.findHunks()
	maxW := 0
	for i := range m.file.lines {
		switch {
		case m.isCollapsedHidden(i, hunks):
			// contributes no width
		case m.isDeleteOnlyPlaceholder(i, hunks):
			maxW = max(maxW, changePrefixWidth+lipgloss.Width(m.deletePlaceholderText(i)))
		default:
			maxW = max(maxW, m.file.lineWidths[i])
		}
	}

	return maxW
}

// renderCollapsedAddLine renders an add line in collapsed mode with modify or add styling.
// When search is active, matching lines use search highlight instead of add/modify styling.
func (m Model) renderCollapsedAddLine(b *strings.Builder, idx int, dl git.DiffLine, modified bool, dec decorations) {
	_, textContent, hasHighlight := m.prepareLineContent(idx, dl)
	isSearchMatch := m.search.matchSet[idx]

	lineStyle := m.resolver.Style(style.StyleKeyLineAdd)
	lineHlStyle := m.resolver.Style(style.StyleKeyLineAddHighlight)
	gutter := " + "
	if modified {
		lineStyle = m.resolver.Style(style.StyleKeyLineModify)
		lineHlStyle = m.resolver.Style(style.StyleKeyLineModifyHighlight)
		gutter = " ~ "
	}

	if isSearchMatch {
		sm := m.resolver.Style(style.StyleKeySearchMatch)
		lineStyle = sm
		lineHlStyle = sm.UnsetForeground()
	}

	gutters := m.rowGutters(idx, dl, dec)

	bgColor := m.resolver.Color(style.ColorKeyAddLineBg)
	prefixFg := m.resolver.LineFg(git.ChangeAdd)
	if modified {
		bgColor = m.resolver.Color(style.ColorKeyModifyLineBg)
		prefixFg = m.resolver.Color(style.ColorKeyModifyLineFg)
	}

	if isSearchMatch {
		// match the non-highlighted search-match path which uses the search-match
		// lipgloss style (fg + bg). When chroma highlighting is on, lineHlStyle
		// drops the foreground for chroma to own content fg, so the prefix wrap
		// must inject search-fg explicitly. bgColor must also flip to SearchBg so
		// the wrapped continuation marker (rendered outside lipgloss via styledWrapMarker)
		// and the right-side extendLineBg padding stay on the same bg as the lineStyle
		// content - otherwise wrap continuation markers and the trailing pad show a
		// visible bg seam when a row is search-matched.
		prefixFg = m.resolver.Color(style.ColorKeySearchFg)
		bgColor = m.resolver.Color(style.ColorKeySearchBg)
	}

	// paint styles the row, or one visual row of it. chroma owns the foreground
	// of highlighted text, so the change marker brings its own there
	paint := func(text string, first bool) string {
		prefix := ""
		if first {
			prefix = gutter
		}

		if hasHighlight {
			return lineHlStyle.Render(m.wrapPrefixForHighlight(prefix, prefixFg, true) + text)
		}

		return lineStyle.Render(prefix + text)
	}

	// wrap mode: break long lines at word boundaries with continuation markers
	if m.modes.wrap {
		m.renderWrappedRows(b, textContent, gutters, bgColor, isSearchMatch, paint)

		return
	}

	content := m.applyHorizontalScroll(paint(textContent, true), bgColor)
	b.WriteString(gutters.first + m.extendLineBg(content, bgColor) + "\n")
}

// deletePlaceholderText returns the text shown for a delete-only hunk placeholder starting at hunkStart.
// Used by both renderDeletePlaceholder and cursorViewportY to stay in sync.
func (m Model) deletePlaceholderText(hunkStart int) string {
	count := 0
	for i := hunkStart; i < len(m.file.lines); i++ {
		ct := m.file.lines[i].ChangeType
		if ct == git.ChangeContext || ct == git.ChangeDivider {
			break
		}

		if ct == git.ChangeRemove {
			count++
		}
	}

	if count == 1 {
		return "⋯ 1 line deleted"
	}

	return fmt.Sprintf("⋯ %d lines deleted", count)
}

// deletePlaceholderVisualHeight returns the number of visual rows a delete-only placeholder
// occupies, accounting for wrap mode and gutter widths.
func (m Model) deletePlaceholderVisualHeight(hunkStart int) int {
	if !m.modes.wrap {
		return 1
	}

	text := m.deletePlaceholderText(hunkStart)

	return len(m.wrapContent(text, m.wrapWidth()))
}

// renderDeletePlaceholder renders a placeholder line for a delete-only hunk in collapsed mode.
// Shows the "N lines deleted" placeholder with remove styling so users know deletions exist and can expand with '.'.
// when search is active, matching placeholders use search highlight instead of remove styling.
func (m Model) renderDeletePlaceholder(b *strings.Builder, idx, hunkStart int, dec decorations) {
	text := m.deletePlaceholderText(hunkStart)

	lineStyle := m.resolver.Style(style.StyleKeyLineRemove)
	bgColor := m.resolver.Color(style.ColorKeyRemoveLineBg)
	isSearchMatch := m.search.matchSet[idx]
	if isSearchMatch {
		// flip both lineStyle and the bg used by the wrap-continuation marker
		// and extendLineBg padding so the placeholder renders consistently on
		// SearchBg (otherwise the marker on the wrapped row carries removeBg
		// while the content carries SearchBg - visible seam).
		lineStyle = m.resolver.Style(style.StyleKeySearchMatch)
		bgColor = m.resolver.Color(style.ColorKeySearchBg)
	}

	// the placeholder stands for several lines, so it has no number of its own
	gutters := m.rowGutters(idx, git.DiffLine{ChangeType: git.ChangeDivider}, dec)

	// wrap mode: break long placeholder at word boundaries
	if m.modes.wrap {
		m.renderWrappedRows(b, text, gutters, bgColor, isSearchMatch, func(text string, first bool) string {
			if first {
				text = " - " + text
			}

			return lineStyle.Render(text)
		})

		return
	}

	content := m.applyHorizontalScroll(lineStyle.Render(" - "+text), bgColor)
	b.WriteString(gutters.first + m.extendLineBg(content, bgColor) + "\n")
}

// hunkStartFor returns the findHunks() start index for the hunk containing diffLines[idx].
// returns -1 if the index is not inside any hunk (context or divider line).
func (m Model) hunkStartFor(idx int, hunks []int) int {
	if len(hunks) == 0 || idx < 0 || idx >= len(m.file.lines) {
		return -1
	}

	if !isChangeRow(m.file.lines[idx]) {
		return -1
	}

	pos := hunkBefore(hunks, idx)
	if pos < 0 {
		return -1
	}

	return hunks[pos]
}

// buildModifiedSet returns a set of diffLines indices for add lines that are "modified"
// (paired with removes in the same hunk). pure-add lines (hunk has no removes) are not included.
func (m Model) buildModifiedSet(hunks []int) map[int]bool {
	result := make(map[int]bool)
	for _, start := range hunks {
		_, end, ok := changeBlock(m.file.lines, start)
		if !ok {
			continue
		}

		// PairLines detects a mixed hunk: when it finds pairs, every add line of
		// the block counts as modified
		block := make([]worddiff.LinePair, 0, end-start+1)
		for _, dl := range m.file.lines[start : end+1] {
			block = append(block, worddiff.LinePair{Content: dl.Content, IsRemove: dl.ChangeType == git.ChangeRemove})
		}

		if len(m.differ.PairLines(block)) == 0 {
			continue
		}

		for i := start; i <= end; i++ {
			if m.file.lines[i].ChangeType == git.ChangeAdd {
				result[i] = true
			}
		}
	}

	return result
}

// cursorHunkStart returns the findHunks() start index for the hunk containing the cursor.
// Returns false if the cursor is not inside any hunk.
func (m Model) cursorHunkStart() (int, bool) {
	hunks := m.findHunks()
	best := m.hunkStartFor(m.nav.diffCursor, hunks)
	if best < 0 {
		return 0, false
	}

	return best, true
}

// toggleCollapsedMode switches between collapsed and expanded diff view.
// Only operates when the diff pane is focused and a file is loaded.
func (m *Model) toggleCollapsedMode() {
	if m.layout.focus != paneDiff || m.file.name == "" {
		return
	}

	m.modes.collapsed.enabled = !m.modes.collapsed.enabled
	m.modes.collapsed.expandedHunks = make(map[int]bool)
	m.nav.onAnnotationRow = false // visible lines change, reset annotation cursor state
	m.adjustCursorIfHidden()
	m.realignSearchCursor()
	m.clampHorizontalScroll() // entering collapsed mode hides wide removes, lowering the bound
	m.layout.viewport.SetContent(m.renderDiff())
}

// toggleHunkExpansion toggles the expansion state of the hunk under the cursor.
// Only operates in collapsed mode. No-op in expanded mode or when cursor is not on a hunk.
func (m *Model) toggleHunkExpansion() {
	if !m.modes.collapsed.enabled {
		return
	}

	hunkStart, ok := m.cursorHunkStart()
	if !ok {
		return
	}

	if m.modes.collapsed.expandedHunks[hunkStart] {
		delete(m.modes.collapsed.expandedHunks, hunkStart)
		m.nav.onAnnotationRow = false // annotations on removed lines become invisible
		m.adjustCursorIfHidden()
		m.realignSearchCursor()
	} else {
		m.modes.collapsed.expandedHunks[hunkStart] = true
	}

	m.clampHorizontalScroll() // re-collapsing a hunk re-hides its removes, lowering the bound
	m.layout.viewport.SetContent(m.renderDiff())
}

// isCollapsedHidden returns true if the line at idx is hidden in collapsed mode.
// A line is hidden when collapsed mode is active, the line is a remove line,
// and its hunk is not expanded. The first line of a delete-only hunk is kept
// visible as a placeholder so users can navigate to it and expand with '.'.
func (m Model) isCollapsedHidden(idx int, hunks []int) bool {
	if !m.modes.collapsed.enabled || idx < 0 || idx >= len(m.file.lines) {
		return false
	}

	if m.file.lines[idx].ChangeType != git.ChangeRemove {
		return false
	}

	hunkStart := m.hunkStartFor(idx, hunks)
	if hunkStart < 0 {
		return true
	}

	if m.modes.collapsed.expandedHunks[hunkStart] {
		return false
	}

	// first line of a delete-only hunk serves as the visible placeholder
	if idx == hunkStart && m.isDeleteOnlyHunk(hunkStart) {
		return false
	}

	return true
}

// isDeleteOnlyPlaceholder returns true if the line at idx is rendered as a synthetic
// delete-only placeholder ("N lines deleted") in collapsed mode. These lines should not
// display or accept annotations - annotations become visible when the hunk is expanded.
func (m Model) isDeleteOnlyPlaceholder(idx int, hunks []int) bool {
	if !m.modes.collapsed.enabled {
		return false
	}

	if idx < 0 || idx >= len(m.file.lines) || m.file.lines[idx].ChangeType != git.ChangeRemove {
		return false
	}

	hunkStart := m.hunkStartFor(idx, hunks)

	return hunkStart >= 0 && idx == hunkStart && !m.modes.collapsed.expandedHunks[hunkStart] && m.isDeleteOnlyHunk(hunkStart)
}

// isDeleteOnlyHunk returns true if the hunk starting at hunkStart contains only remove lines.
func (m Model) isDeleteOnlyHunk(hunkStart int) bool {
	for i := hunkStart; i < len(m.file.lines); i++ {
		ct := m.file.lines[i].ChangeType
		if ct == git.ChangeContext || ct == git.ChangeDivider {
			break
		}

		if ct == git.ChangeAdd {
			return false
		}
	}

	return true
}

// firstVisibleInHunk returns the first visible line index starting from hunkStart.
// In collapsed mode, this skips hidden removed lines. In expanded mode, returns hunkStart unchanged.
// returns -1 if the hunk has no visible lines (delete-only hunk in collapsed mode).
func (m Model) firstVisibleInHunk(hunkStart int, hunks []int) int {
	if !m.isCollapsedHidden(hunkStart, hunks) {
		return hunkStart
	}

	for i := hunkStart + 1; i < len(m.file.lines); i++ {
		if m.file.lines[i].ChangeType == git.ChangeDivider || m.file.lines[i].ChangeType == git.ChangeContext {
			break // past the hunk boundary
		}

		if !m.isCollapsedHidden(i, hunks) {
			return i
		}
	}

	return -1 // no visible lines in this hunk (delete-only, not expanded)
}

// adjustCursorIfHidden moves the cursor to the nearest visible line if it is currently
// on a hidden removed line in collapsed mode. Searches forward first, then backward.
// falls back to nearest divider if no content line is visible (delete-only file).
func (m *Model) adjustCursorIfHidden() {
	if !m.modes.collapsed.enabled || m.nav.diffCursor < 0 || m.nav.diffCursor >= len(m.file.lines) {
		return
	}

	hunks := m.findHunks()
	if !m.isCollapsedHidden(m.nav.diffCursor, hunks) {
		return
	}

	// search forward for nearest visible non-divider line
	for i := m.nav.diffCursor + 1; i < len(m.file.lines); i++ {
		if m.file.lines[i].ChangeType != git.ChangeDivider && !m.isCollapsedHidden(i, hunks) {
			m.nav.diffCursor = i

			return
		}
	}

	// search backward for nearest visible non-divider line
	for i := m.nav.diffCursor - 1; i >= 0; i-- {
		if m.file.lines[i].ChangeType != git.ChangeDivider && !m.isCollapsedHidden(i, hunks) {
			m.nav.diffCursor = i

			return
		}
	}

	// no visible content line found (delete-only file). fall back to nearest divider
	for i := m.nav.diffCursor + 1; i < len(m.file.lines); i++ {
		if m.file.lines[i].ChangeType == git.ChangeDivider {
			m.nav.diffCursor = i

			return
		}
	}

	for i := m.nav.diffCursor - 1; i >= 0; i-- {
		if m.file.lines[i].ChangeType == git.ChangeDivider {
			m.nav.diffCursor = i

			return
		}
	}
}
