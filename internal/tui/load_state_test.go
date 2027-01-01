package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
)

func TestFocusChange_RepaintsCursor(t *testing.T) {
	diffs := map[string][]git.DiffLine{"a.go": contextRows("a", 20), "b.go": contextRows("b", 20)}
	for _, k := range []tea.KeyMsg{{Type: tea.KeyTab}, {Type: tea.KeyEnter}, {Type: tea.KeyRight}} {
		t.Run(k.String(), func(t *testing.T) {
			m := openDiff(t, []string{"a.go", "b.go"}, diffs)
			m.layout.focus = paneTree
			m.layout.viewport.SetContent(m.renderDiff())
			require.Equal(t, 0, strings.Count(m.View(), "▶"))

			m = send(t, m, k)
			require.Equal(t, paneDiff, m.layout.focus)
			assert.Equal(t, 1, strings.Count(m.View(), "▶"))

			m = send(t, m, tea.KeyMsg{Type: tea.KeyTab})
			assert.Equal(t, 0, strings.Count(m.View(), "▶"))
		})
	}
}

func TestLoadError_DoesNotOutliveItsFile(t *testing.T) {
	diffs := map[string][]git.DiffLine{"a.go": contextRows("a", 20), "b.go": contextRows("b", 20)}
	m := openDiff(t, []string{"a.go", "b.go"}, diffs)
	m.layout.focus = paneTree
	m = send(t, m, keyRunes("j"))
	m = send(t, m, fileLoadedMsg{file: "b.go", seq: m.file.loadSeq, err: errors.New("boom")})
	require.Contains(t, m.View(), "boom")
	assert.Empty(t, m.file.lines, "no stale lines left to annotate")

	next, cmd := m.Update(keyRunes("k"))
	m = drainCmd(t, next.(Model), cmd)
	assert.Equal(t, "a.go", m.tree.SelectedFile())
	assert.NotContains(t, m.View(), "boom")
	assert.Contains(t, m.View(), "a5")
}

func TestCompactToggle_KeepsPendingFile(t *testing.T) {
	diffs := map[string][]git.DiffLine{"a.go": contextRows("a", 20), "b.go": contextRows("b", 20)}
	m := openDiff(t, []string{"a.go", "b.go"}, diffs)
	m.compact.applicable = true
	m.layout.focus = paneTree
	m = send(t, m, keyRunes("j"))
	require.Equal(t, "b.go", m.tree.SelectedFile())

	cmd := m.toggleCompactMode()
	m = send(t, m, cmd())
	assert.Equal(t, "b.go", m.file.name)
}

func TestReload_OnlyFilterWithoutMatchesDropsFile(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
	m.session.only = []string{"a.go"}
	m.filesLoadSeq++
	m = send(t, m, filesLoadedMsg{seq: m.filesLoadSeq}, keyRunes("j"))

	assert.Contains(t, m.View(), "no files match")
	assert.NotContains(t, m.View(), "a5")
	assert.Empty(t, m.file.lines)
}
