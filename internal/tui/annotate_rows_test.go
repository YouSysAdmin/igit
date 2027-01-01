package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
)

// withRemotes puts PR comments on the given new-side lines of a.go.
func withRemotes(m Model, lines ...int) Model {
	notes := make([]RemoteNote, 0, len(lines))
	for _, n := range lines {
		notes = append(notes, RemoteNote{File: "a.go", Line: n, Side: "RIGHT", Body: fmt.Sprint("remote", n)})
	}

	m.remoteNotes = map[string][]RemoteNote{"a.go": notes}
	m.remoteByKey = m.indexRemoteNotes()

	return m
}

func TestAnnotNav_DoesNotStickOnSharedLine(t *testing.T) {
	rows := contextRows("a", 20)
	rows[9], rows[14] = addedRow(10), addedRow(15)
	m := withRemotes(openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": rows}), 10, 15)
	m.store.Add(annot.Annotation{File: "a.go", Line: 10, Type: "+", Comment: "own"})

	press := func(k string) int {
		m = send(t, m, keyRunes(k))

		return m.nav.diffCursor
	}
	m.nav.diffCursor = 0
	assert.Equal(t, []int{9, 14, 14}, []int{press("}"), press("}"), press("}")}, "forward")
	assert.Equal(t, []int{9, 9}, []int{press("{"), press("{")}, "backward")

	m.store.Clear()
	m.nav.diffCursor, m.nav.onAnnotationRow = 19, false
	assert.Equal(t, []int{14, 9}, []int{press("{"), press("{")}, "PR comments only")
}

func TestRemoteNote_ShowsCursor(t *testing.T) {
	rows := contextRows("a", 20)
	rows[9] = addedRow(10)
	m := withRemotes(openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": rows}), 10)
	m.nav.diffCursor = 0
	m.layout.viewport.SetContent(m.renderDiff())
	m = send(t, m, keyRunes("}"))

	require.Equal(t, 9, m.nav.diffCursor)
	assert.Equal(t, 1, strings.Count(m.View(), "▶"))
}

func TestAnnotationRows_BodyWithTabsAndControls(t *testing.T) {
	for name, body := range map[string]string{
		"tabs":     strings.Repeat("\tab", 30),
		"lone cr":  "one\rtwo\rthree",
		"controls": "x\x1b[2Jy\x07",
	} {
		t.Run(name, func(t *testing.T) {
			m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
			m.store.Add(annot.Annotation{File: "a.go", Line: 1, Type: " ", Comment: body})
			m.nav.diffCursor = 0
			m.syncViewportToCursor()
			view := m.View()
			assert.Equal(t, 30, lipgloss.Height(view))
			assert.NotContains(t, view, "\x1b[2J")
			assert.NotContains(t, view, "\r")

			m = send(t, m, tea.MouseMsg{X: 60, Y: screenRow(m, " a10 "), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
			assert.Equal(t, 9, m.nav.diffCursor, "a click selects the row it lands on")
		})
	}
}

func TestHiddenAnnotations_TakeNoRows(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
	m.store.Add(annot.Annotation{File: "a.go", Line: 1, Type: " ", Comment: "1\n2\n3\n4\n5"})
	m.setPaneAnnotationsHidden(true)
	m.nav.diffCursor = 10

	rows := strings.Split(ansi.Strip(m.renderDiff()), "\n")
	assert.Contains(t, rows[m.cursorViewportY()], "a11")
}

func TestAnnotList_JumpsToNoteOutsideTheDiff(t *testing.T) {
	m := withRemotes(openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)}), 500)
	m.nav.diffCursor = 5
	items := m.buildAnnotListSpec().Items
	require.Len(t, items, 1)

	next, _, ok := m.tryJumpToAnnotationTarget(&items[0].AnnotationTarget)
	require.True(t, ok)
	assert.Equal(t, -1, next.(Model).nav.diffCursor, "the note is drawn in the file block")
}

func TestHunkNav_NoFurtherHunkKeepsCursorPainted(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": {addedRow(1)}})
	m.store.Add(annot.Annotation{File: "a.go", Line: 1, Type: "+", Comment: "N"})
	m.nav.onAnnotationRow = true
	m.file.singleFile = true
	m.syncViewportToCursor()

	for _, k := range []string{"]", "["} {
		m = send(t, m, keyRunes(k))
		painted := m.layout.viewport.View()
		m.layout.viewport.SetContent(m.renderDiff())
		assert.Equal(t, m.layout.viewport.View(), painted, "the screen shows the state after %s", k)
	}
}
