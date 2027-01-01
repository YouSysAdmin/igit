package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/tui/worddiff"
)

// searchHistoryMax bounds the retained per-session search-query history.
// When exceeded, oldest entries are dropped.
const searchHistoryMax = 50

// startSearch creates a search textinput and enters searching mode.
func (m *Model) startSearch() tea.Cmd {
	m.clearPendingInputState()
	ti := textinput.New()
	ti.Placeholder = "/"
	cmd := ti.Focus()
	ti.CharLimit = 200
	ti.Width = max(10, m.layout.width-m.layout.treeWidth-10)
	m.search.input = ti
	m.search.active = true
	m.search.historyIdx = len(m.search.history)

	return cmd
}

// submitSearch processes the search query and finds matches in diffLines.
// Empty input clears the search, otherwise stores lowercase term, scans for
// case-insensitive matches, and jumps to the first match at or after the cursor.
func (m *Model) submitSearch() {
	query := m.search.input.Value()
	if strings.TrimSpace(query) == "" {
		m.clearSearch()
		m.search.active = false

		return
	}

	m.search.term = strings.ToLower(query)
	m.appendSearchHistory(query)
	m.search.matches = nil
	m.search.cursor = 0

	for i, dl := range m.file.lines {
		if strings.Contains(strings.ToLower(displayText(dl.Content, m.cfg.tabSpaces)), m.search.term) {
			m.search.matches = append(m.search.matches, i)
		}
	}

	m.search.active = false

	if len(m.search.matches) == 0 {
		return
	}

	idx := m.findFirstVisibleMatch(m.nav.diffCursor)
	if idx < 0 {
		return
	}

	m.search.cursor = idx
	m.nav.diffCursor = m.search.matches[idx]
	m.nav.onAnnotationRow = false
	m.centerViewportOnCursor()
}

// nextSearchMatch advances to the next search match with wrap-around.
// In collapsed mode, hidden removed lines are skipped.
func (m *Model) nextSearchMatch() {
	if len(m.search.matches) == 0 {
		return
	}

	hunks := m.findHunks()
	start := m.search.cursor
	for {
		m.search.cursor = (m.search.cursor + 1) % len(m.search.matches)
		if !m.isCollapsedHidden(m.search.matches[m.search.cursor], hunks) {
			break
		}

		if m.search.cursor == start {
			return // all matches are hidden
		}
	}

	m.nav.diffCursor = m.search.matches[m.search.cursor]
	m.nav.onAnnotationRow = false
	m.centerViewportOnCursor()
}

// prevSearchMatch moves to the previous search match with wrap-around.
// In collapsed mode, hidden removed lines are skipped.
func (m *Model) prevSearchMatch() {
	if len(m.search.matches) == 0 {
		return
	}

	hunks := m.findHunks()
	start := m.search.cursor
	for {
		m.search.cursor--
		if m.search.cursor < 0 {
			m.search.cursor = len(m.search.matches) - 1
		}

		if !m.isCollapsedHidden(m.search.matches[m.search.cursor], hunks) {
			break
		}

		if m.search.cursor == start {
			return // all matches are hidden
		}
	}

	m.nav.diffCursor = m.search.matches[m.search.cursor]
	m.nav.onAnnotationRow = false
	m.centerViewportOnCursor()
}

// cancelSearch exits searching mode without submitting.
func (m *Model) cancelSearch() {
	m.search.active = false
}

// appendSearchHistory records query in the in-session history. Consecutive
// duplicates are skipped (less-style dedup). When the cap is exceeded, the
// oldest entries are dropped. historyIdx is reset to the draft slot so the
// next recall starts from "no recall active".
func (m *Model) appendSearchHistory(query string) {
	if n := len(m.search.history); n == 0 || m.search.history[n-1] != query {
		m.search.history = append(m.search.history, query)
		if len(m.search.history) > searchHistoryMax {
			m.search.history = m.search.history[len(m.search.history)-searchHistoryMax:]
		}
	}

	m.search.historyIdx = len(m.search.history)
}

// recallHistory walks the in-session search history. direction -1 walks toward
// older queries, +1 walks toward newer. Clamps to [0, len(history)]. the
// upper bound represents the "draft" slot (input cleared, no recall active).
// No-op when history is empty.
func (m *Model) recallHistory(direction int) {
	if len(m.search.history) == 0 {
		return
	}

	idx := max(m.search.historyIdx+direction, 0)
	idx = min(idx, len(m.search.history))
	if idx == len(m.search.history) {
		m.search.input.SetValue("")
	} else {
		m.search.input.SetValue(m.search.history[idx])
	}

	m.search.input.CursorEnd()
	m.search.historyIdx = idx
}

// realignSearchCursor updates searchCursor to the nearest visible match at or after diffCursor.
// Called after adjustCursorIfHidden moves diffCursor so the [X/Y] display stays accurate
// and n/N navigation starts from the correct position.
func (m *Model) realignSearchCursor() {
	if len(m.search.matches) == 0 {
		return
	}

	if idx := m.findFirstVisibleMatch(m.nav.diffCursor); idx >= 0 {
		m.search.cursor = idx
	}
}

// findFirstVisibleMatch returns the searchMatches index of the first visible match
// at or after startIdx, with wrap-around. Returns -1 if no visible match exists.
func (m *Model) findFirstVisibleMatch(startIdx int) int {
	hunks := m.findHunks()
	// scan forward from startIdx
	for i, idx := range m.search.matches {
		if idx >= startIdx && !m.isCollapsedHidden(idx, hunks) {
			return i
		}
	}

	// wrap: scan from beginning
	for i, idx := range m.search.matches {
		if !m.isCollapsedHidden(idx, hunks) {
			return i
		}
	}

	return -1
}

// clearSearch resets per-query search state (term, matches, cursor, matchSet).
// session-scoped history fields are intentionally preserved.
func (m *Model) clearSearch() {
	m.search.term = ""
	m.search.matches = nil
	m.search.cursor = 0
	m.search.matchSet = nil
}

// foldMatches returns the byte ranges of every case-insensitive occurrence of
// term in text. term is already lowercase. Lowercasing can change how many bytes
// a letter takes, so the offsets are mapped back to text.
func foldMatches(text, term string) []worddiff.Range {
	lower := strings.ToLower(text)
	if term == "" || !strings.Contains(lower, term) {
		return nil
	}

	origin := func(i int) int { return i }
	if strings.ContainsFunc(text, func(r rune) bool { return r >= utf8.RuneSelf }) {
		offsets := make([]int, 0, len(lower)+1)
		for i, r := range text {
			for range utf8.RuneLen(unicode.ToLower(r)) {
				offsets = append(offsets, i)
			}
		}

		offsets = append(offsets, len(text))
		origin = func(i int) int { return offsets[i] }
	}

	var matches []worddiff.Range
	for from := 0; ; {
		idx := strings.Index(lower[from:], term)
		if idx < 0 {
			return matches
		}

		start := from + idx
		from = start + len(term)
		matches = append(matches, worddiff.Range{Start: origin(start), End: origin(from)})
	}
}

// buildSearchMatchSet converts searchMatches slice into a map for O(1) lookup during rendering.
// Returns nil when there are no matches. Callers assign the result to m.search.matchSet,
// which is read by render sub-methods (renderDiffLine, renderCollapsedAddLine, renderDeletePlaceholder)
// on the same value-receiver copy - the field acts as a render-pass local shared via the copy.
func (m Model) buildSearchMatchSet() map[int]bool {
	if len(m.search.matches) == 0 {
		return nil
	}

	result := make(map[int]bool, len(m.search.matches))
	for _, idx := range m.search.matches {
		result[idx] = true
	}

	return result
}

// handleSearchKey handles key messages during search input mode.
func (m Model) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		m.submitSearch()
		m.layout.viewport.SetContent(m.renderDiff()) // refresh viewport to clear/update highlights

		return m, nil
	case tea.KeyEsc:
		m.cancelSearch()

		return m, nil
	case tea.KeyUp, tea.KeyCtrlP:
		m.recallHistory(-1)

		return m, nil
	case tea.KeyDown, tea.KeyCtrlN:
		m.recallHistory(+1)

		return m, nil
	default:
		var cmd tea.Cmd
		m.search.input, cmd = m.search.input.Update(msg)

		return m, cmd
	}
}
