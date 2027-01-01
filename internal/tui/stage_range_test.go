package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
)

func TestStageRange_EndsWhenAnotherFileLoads(t *testing.T) {
	short := []git.DiffLine{addedRow(1)}
	m := openDiff(t, []string{"a.go", "b.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20), "b.go": short})
	m.stage.applicable = true
	m = send(t, m, tea.KeyMsg{Type: tea.KeyEnd}, keyRunes("V"))
	require.Equal(t, 19, m.stage.rangeAnchor)

	m.requestFileDiff("b.go")
	m = send(t, m, fileLoadedMsg{file: "b.go", seq: m.file.loadSeq, lines: short})
	assert.Equal(t, -1, m.stage.rangeAnchor, "a range belongs to the file it was started in")
	assert.NotPanics(t, func() { send(t, m, keyRunes("s")) })
}

func TestStageRange_ReachesFileAnnotationRow(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": {addedRow(1), addedRow(2)}})
	m.store.Add(annot.Annotation{File: "a.go", Comment: "file"})
	m.stage.applicable = true
	m.nav.diffCursor = 0
	m = send(t, m, keyRunes("V"), keyRunes("k"))
	require.Equal(t, -1, m.nav.diffCursor)

	require.NotPanics(t, func() { m = send(t, m, keyRunes("s")) })
	assert.Equal(t, 1, strings.Count(m.renderDiff(), "┃"), "only the first line was in the range")
}

func TestCollapsed_ShowsRangeAndStageMarks(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{
		"a.go": {addedRow(1), addedRow(2), addedRow(3), addedRow(4)},
	})
	m.stage.applicable = true
	m = send(t, m, keyRunes("V"), keyRunes("j"), keyRunes("j"))
	count := func(glyph string, collapsed bool) int {
		m.modes.collapsed.enabled = collapsed
		m.invalidateRenderCaches()

		return strings.Count(m.renderDiff(), glyph)
	}
	require.Positive(t, count("▎", false))
	assert.Equal(t, count("▎", false), count("▎", true), "range")

	m = send(t, m, keyRunes("s"))
	require.Positive(t, count("┃", false))
	assert.Equal(t, count("┃", false), count("┃", true), "stage marks")
}
