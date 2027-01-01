package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/tui/overlay"
)

func wheel(x, y int, down bool) tea.MouseMsg {
	b := tea.MouseButtonWheelUp
	if down {
		b = tea.MouseButtonWheelDown
	}

	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: b}
}

func click(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

func TestCommitModel_MouseSidePane(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	// rows: 0 Staged header, 1 both.go, 2 staged.go, 3 Unstaged header, 4 a.go, 5 both.go, 6 new.txt
	cmd := c.Update(wheel(3, 5, true))
	runCmd(t, c, cmd)
	assert.Equal(t, 2, c.list.CursorIndex())
	assert.Equal(t, "staged.go", c.staging.spec.Path)
	c.Update(wheel(3, 5, false))
	assert.Equal(t, 1, c.list.CursorIndex())

	// click row 4 (a.go): y = 3 (border + tabs + spacer) + 4
	c.focus = focusDiff
	cmd = c.Update(click(3, 7))
	runCmd(t, c, cmd)
	assert.Equal(t, focusSide, c.focus)
	fr, ok := c.cursorFile()
	require.True(t, ok)
	assert.Equal(t, "a.go", fr.file.Path)
	assert.False(t, fr.staged)

	// clicks on headers, borders and empty rows do nothing
	before := c.list.CursorIndex()
	assert.Nil(t, c.Update(click(3, 3)))
	assert.Nil(t, c.Update(click(3, 0)))
	assert.Nil(t, c.Update(click(3, 2)))
	assert.Nil(t, c.Update(click(3, 30)))
	assert.Equal(t, before, c.list.CursorIndex())
	assert.Nil(t, c.Update(tea.MouseMsg{X: 3, Y: 7, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft}))
}

func TestCommitModel_MouseDiffPane(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	x := c.sideWidth() + 5
	// wheel over the diff column reaches the embedded model's debounced scroll
	cmd := c.Update(wheel(x, 10, true))
	assert.True(t, c.diff.wheel.renderPending || cmd == nil, "wheel is handled by the diff model")
	// a click in the diff places the cursor and focuses the pane
	c.Update(click(x, 3))
	assert.Equal(t, focusDiff, c.focus)
	// the debounce message is forwarded to the diff model
	c.Update(wheelDebounceMsg{gen: c.diff.wheel.gen})
	assert.False(t, c.diff.wheel.renderPending)

	// overlays swallow mouse events. An unsized model ignores them
	c.Update(keyRunes("?"))
	assert.Nil(t, c.Update(click(x, 3)))
	assert.True(t, c.overlay.Active())
	fresh, err := NewCommitModel(*testCommitConfig())
	require.NoError(t, err)
	assert.Nil(t, fresh.Update(click(1, 1)))
}

func TestCommitModel_GlobalNavigation(t *testing.T) {
	repo := newRepoMock(sampleStatus())
	c := newTestCommit(t, repo)
	loadAll(t, c)
	c.installRaw(c.staging.spec, twoBlockRaw)
	// ] and [ work from the side pane
	assert.Equal(t, focusSide, c.focus)
	assert.Equal(t, 1, c.diff.paneCursor())
	press(t, c, "]")
	assert.Equal(t, 2, c.diff.paneCursor(), "first change block")
	press(t, c, "]")
	assert.Equal(t, 5, c.diff.paneCursor(), "second change block")
	press(t, c, "[")
	assert.Equal(t, 2, c.diff.paneCursor())
	// n / p move the file list even while the diff pane has focus
	press(t, c, "enter")
	assert.Equal(t, focusDiff, c.focus)
	press(t, c, "n")
	fr, _ := c.cursorFile()
	assert.Equal(t, "staged.go", fr.file.Path)
	press(t, c, "p")
	fr, _ = c.cursorFile()
	assert.Equal(t, "both.go", fr.file.Path)
	press(t, c, "N")
	fr, _ = c.cursorFile()
	assert.Equal(t, "both.go", fr.file.Path, "already at the first item")
	// on a history tab n/p walk that list
	press(t, c, "2")
	press(t, c, "n")
	b, ok := c.cursorBranch()
	require.True(t, ok)
	assert.Equal(t, "feature", b.Name)
	// empty diff: hunk keys are inert
	c.installRaw(c.staging.spec, "")
	assert.Nil(t, c.Update(keyRunes("]")))
}

func TestCommitModel_ClickTabs(t *testing.T) {
	for _, width := range []int{200, 120, 100, 60} {
		c := newTestCommit(t, newRepoMock(sampleStatus()))
		c.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		loadAll(t, c)
		for _, want := range []commitTab{tabBranches, tabLog, tabStash, tabFiles} {
			// what a click hits is read off the screen, not off the layout code
			strip := ansi.Strip(strings.Split(c.View(), "\n")[1])
			label := want.String()
			if !strings.Contains(strip, label) {
				label = ">"
			}

			before, _, found := strings.Cut(strip, label)
			require.True(t, found, "width %d: %q has no %q", width, strip, label)
			drainCommit(t, c, c.Update(click(lipgloss.Width(before), 1)))
			assert.Equal(t, want, c.tab, "width %d, strip %q", width, strip)
			assert.Equal(t, focusSide, c.focus)
		}
	}
}

func TestCommitModel_ClickPreviousTabInNarrowPane(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	c.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	loadAll(t, c)
	strip := ansi.Strip(strings.Split(c.View(), "\n")[1])
	require.Contains(t, strip, "< Files >")
	before, _, _ := strings.Cut(strip, "<")
	x := lipgloss.Width(before)
	for _, dx := range []int{-1, 0, 1} {
		drainCommit(t, c, c.switchTab(tabFiles))
		drainCommit(t, c, c.Update(click(x+dx, 1)))
		assert.Equal(t, tabStash, c.tab, "offset %d", dx)
	}

	assert.Nil(t, c.Update(click(x+2, 1)), "the active tab is already open")
	assert.Equal(t, tabStash, c.tab)
}

func TestCommitModel_ClickMenuItem(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	press(t, c, "A")
	require.Equal(t, overlay.KindMenu, c.overlay.Kind())
	for y, line := range strings.Split(c.View(), "\n") {
		if before, _, ok := strings.Cut(ansi.Strip(line), "[k]"); ok {
			c.Update(click(lipgloss.Width(before), y))

			break
		}
	}

	assert.Equal(t, overlay.KindConfirm, c.overlay.Kind(), "the click picked amend, which asks first")
}

func TestCommitModel_MenuAndConfirmOnUkrainianLayout(t *testing.T) {
	c := newTestCommit(t, newRepoMock(sampleStatus()))
	loadAll(t, c)
	press(t, c, "Ф") // A
	require.Equal(t, overlay.KindMenu, c.overlay.Kind())
	press(t, c, "л") // k
	require.Equal(t, overlay.KindConfirm, c.overlay.Kind())
	press(t, c, "т") // n
	assert.False(t, c.overlay.Active())
}
