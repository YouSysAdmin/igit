package overlay

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/style"
)

// composeOn returns the plain screen of a width x height terminal with the popup
// over the panes, which leave the last row to the status bar.
func composeOn(mgr *Manager, width, height int) string {
	base := strings.TrimSuffix(strings.Repeat(strings.Repeat(" ", width)+"\n", height-1), "\n")

	return ansi.Strip(mgr.Compose(base, RenderCtx{Width: width, Height: height, Resolver: style.PlainResolver()}))
}

func TestAnnotList_KeepsSelectionAfterShrink(t *testing.T) {
	items := make([]AnnotationItem, 0, 40)
	for i := range 40 {
		items = append(items, annotItem("a.go", i+1, "+", "c"))
	}

	mgr := NewManager()
	mgr.OpenAnnotList(annotListSpec(items...))
	composeOn(mgr, 120, 30)
	for range 20 {
		mgr.HandleKey(tea.KeyMsg{Type: tea.KeyDown}, keymap.ActionDown)
	}

	require.Contains(t, composeOn(mgr, 120, 30), "> a.go:21 ")

	assert.Contains(t, composeOn(mgr, 120, 16), "> a.go:21 ")
}

func TestAnnotList_OneRowPerItem(t *testing.T) {
	tests := []struct{ name, file, comment string }{
		{name: "long name", file: strings.Repeat("longfilename", 9) + ".go", comment: "c"},
		{name: "control characters in the name", file: "a\x1b[2J\nb.go", comment: "c"},
		{name: "tabs in the comment", file: "a.go", comment: strings.Repeat("\tab", 30)},
		{name: "carriage return in the comment", file: "a.go", comment: "one\rtwo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := NewManager()
			mgr.OpenAnnotList(annotListSpec(annotItem(tt.file, 1, "+", tt.comment), annotItem(tt.file, 2, "+", tt.comment)))
			for _, width := range []int{20, 60, 120} {
				box := mgr.annotLst.render(RenderCtx{Width: width, Height: 30, Resolver: style.PlainResolver()}, mgr)
				assert.Equal(t, 6, lipgloss.Height(box), "two items, padding and border at width %d", width)
				assert.NotContains(t, box, "\x1b[2J")
				assert.NotContains(t, box, "\r")
			}
		})
	}
}

func TestErrorPopup_FitsTheScreen(t *testing.T) {
	for name, summary := range map[string]string{"short": "short", "long": strings.Repeat("summary ", 60)} {
		t.Run(name, func(t *testing.T) {
			mgr := NewManager()
			mgr.OpenError(ErrorSpec{Title: "t", Summary: summary, Detail: strings.Repeat("\tline of output\n", 100)})
			out := composeOn(mgr, 100, 30)

			assert.Contains(t, out, "[esc] close")
			assert.Contains(t, out, "└", "the bottom border is visible")
			assert.Equal(t, 29, lipgloss.Height(out))
			assert.Equal(t, 100, lipgloss.Width(out))
		})
	}
}

func TestInfo_TabsInCommitBodyFitTheScreen(t *testing.T) {
	commits := make([]git.CommitInfo, 0, 30)
	for range 30 {
		commits = append(commits, git.CommitInfo{Hash: "abc", Subject: "S", Body: strings.Repeat("\tab", 60)})
	}

	mgr := NewManager()
	mgr.OpenInfo(InfoSpec{Commits: commits, CommitsApplicable: true, CommitsLoaded: true})

	assert.Contains(t, composeOn(mgr, 120, 30), "└", "the bottom border is visible")
}

func TestThemeSelect_FilterTakesSpaceAndBoundLetter(t *testing.T) {
	mgr := NewManager()
	mgr.OpenThemeSelect(ThemeSelectSpec{Items: []ThemeItem{{Name: "nord"}, {Name: "my Theme"}}})
	for _, r := range "my" {
		mgr.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}, "")
	}

	mgr.HandleKey(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, "")
	out := mgr.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}}, keymap.ActionThemeSelect)

	assert.Equal(t, OutcomeNone, out.Kind)
	require.True(t, mgr.Active())
	assert.Equal(t, "my T", mgr.themeSel.filter)
	assert.Len(t, mgr.themeSel.entries, 1)
}

func TestMenu_ScrollsWhenTaller(t *testing.T) {
	items := make([]MenuItem, 0, 30)
	for i := range 30 {
		items = append(items, MenuItem{ID: string(rune('a' + i)), Label: "item " + strings.Repeat("i", i+1)})
	}

	mgr := NewManager()
	mgr.OpenMenu(MenuSpec{Items: items})
	composeOn(mgr, 80, 16)
	for range 29 {
		mgr.HandleKey(tea.KeyMsg{Type: tea.KeyDown}, keymap.ActionDown)
	}

	out := composeOn(mgr, 80, 16)
	assert.Contains(t, out, "item "+strings.Repeat("i", 30))
	assert.Contains(t, out, "└")
}
