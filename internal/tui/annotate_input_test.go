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

func TestAnnotation_LoadWhileTypingDoesNotMoveIt(t *testing.T) {
	diffs := map[string][]git.DiffLine{"a.go": contextRows("a", 20), "b.go": contextRows("b", 20)}
	enter := tea.KeyMsg{Type: tea.KeyEnter}

	for name, closeKey := range map[string]tea.KeyMsg{"saved": enter, "canceled": {Type: tea.KeyEsc}} {
		t.Run(name, func(t *testing.T) {
			m := openDiff(t, []string{"a.go", "b.go"}, diffs)
			m.nav.diffCursor = 9
			m.requestFileDiff("b.go")
			m = send(t, m, enter, keyRunes("note"))
			require.True(t, m.annot.annotating)

			m = send(t, m, fileLoadedMsg{file: "b.go", seq: m.file.loadSeq, lines: diffs["b.go"]})
			next, cmd := m.Update(closeKey)
			m = next.(Model)
			if cmd != nil {
				m = drainCmd(t, m, cmd)
			}

			assert.Empty(t, m.store.Get("b.go"))
			assert.Equal(t, "b.go", m.file.name, "the load lands once the input is closed")
			if closeKey.Type == tea.KeyEsc {
				assert.Empty(t, m.store.Get("a.go"))

				return
			}

			require.Len(t, m.store.Get("a.go"), 1)
			assert.Equal(t, 10, m.store.Get("a.go")[0].Line)
		})
	}
}

// drainCmd runs cmd and everything it leads to, batches included.
func drainCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}

	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = drainCmd(t, m, c)
		}

		return m
	}

	if msg == nil {
		return m
	}

	next, after := m.Update(msg)

	return drainCmd(t, next.(Model), after)
}

func TestAnnotationInput_ShowsTextOfExactWidth(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
	m = send(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(t, m, keyRunes(strings.Repeat("x", m.annot.input.Width())))

	assert.Equal(t, m.annot.input.LineInfo().Height, m.annot.input.Height())
	assert.Contains(t, m.View(), "xxxx")
}

func TestAnnotationInput_KeepsLongNote(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
	m.store.Add(annot.Annotation{File: "a.go", Line: 1, Type: " ", Comment: strings.Repeat("y", 9000)})
	m = send(t, m, tea.KeyMsg{Type: tea.KeyEnter}, tea.KeyMsg{Type: tea.KeyEnter})

	assert.Len(t, m.store.Get("a.go")[0].Comment, 9000)
}

func TestFileAnnotation_CancelRestoresCursor(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 60)})
	m.nav.diffCursor = 30
	m.syncViewportToCursor()
	offset := m.layout.viewport.YOffset
	m = send(t, m, keyRunes("A"))
	require.True(t, m.annot.annotating)

	m = send(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	assert.Equal(t, 30, m.nav.diffCursor)
	assert.Equal(t, offset, m.layout.viewport.YOffset)
	assert.Equal(t, 1, strings.Count(m.View(), "▶"))
}

func TestHeldLoads_EditorReturnSavesToItsTarget(t *testing.T) {
	diffs := map[string][]git.DiffLine{"a.go": contextRows("a", 20), "b.go": contextRows("b", 20)}
	m := openDiff(t, []string{"a.go", "b.go"}, diffs)
	m.nav.diffCursor = 9
	m = send(t, m, tea.KeyMsg{Type: tea.KeyEnter}, keyRunes("x"))
	target := m.annot.target
	m.requestFileDiff("b.go")
	m = send(t, m, fileLoadedMsg{file: "b.go", seq: m.file.loadSeq, lines: diffs["b.go"]})
	m = send(t, m, editorFinishedMsg{content: "from editor", annotTarget: target})

	require.Len(t, m.store.Get("a.go"), 1)
	assert.Equal(t, 10, m.store.Get("a.go")[0].Line)
	assert.Equal(t, "from editor", m.store.Get("a.go")[0].Comment)
	assert.Empty(t, m.store.Get("b.go"))
}
