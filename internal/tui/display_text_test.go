package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/highlight"
)

func TestDiff_ControlCharactersAreNotPainted(t *testing.T) {
	content := "x\x1b]0;pwned\x07y\x1b[2Jz\rOVER"
	for _, collapsed := range []bool{false, true} {
		m := openDiff(t, []string{"a.txt"}, map[string][]git.DiffLine{
			"a.txt": {{NewNum: 1, Content: content, ChangeType: git.ChangeAdd}},
		})
		m.modes.collapsed.enabled = collapsed
		m.layout.viewport.SetContent(m.renderDiff())
		view := m.View()

		assert.NotContains(t, view, "\x1b]0;")
		assert.NotContains(t, view, "\x1b[2J")
		assert.NotContains(t, view, "\r")
		assert.NotContains(t, view, "\x07")
		assert.Contains(t, ansi.Strip(view), "OVER")
		assert.Equal(t, content, m.file.lines[0].Content, "the content itself stays raw")
	}
}

func TestDiff_LoneCRKeepsRowsAligned(t *testing.T) {
	lines := []git.DiffLine{
		{NewNum: 1, Content: "a := 1\rb", ChangeType: git.ChangeAdd},
		{NewNum: 2, Content: "second()", ChangeType: git.ChangeAdd},
		{NewNum: 3, Content: "third()", ChangeType: git.ChangeAdd},
	}
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": lines})
	m.highlighter = highlight.New("monokai", true)
	m = send(t, m, fileLoadedMsg{file: "a.go", seq: m.file.loadSeq, lines: lines})

	rows := strings.Split(ansi.Strip(m.renderDiff()), "\n")
	assert.Contains(t, rows[1], "second()")
	assert.Contains(t, rows[2], "third()")
}

func TestSearch_HighlightCoversTheMatch(t *testing.T) {
	tests := []struct {
		name, line, term, want string
	}{
		{name: "plain", line: "a needle tail", term: "needle", want: "needle"},
		{name: "lowercase is longer", line: "İİİ needle tail", term: "needle", want: "needle"},
		{name: "lowercase is shorter", line: "\u212a\u212a\u212a needle tail", term: "needle", want: "needle"},
		{name: "case differs", line: "xx NeeDLe", term: "needle", want: "NeeDLe"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 2)})
			m.search.term = tt.term
			got := m.highlightSearchMatches(tt.line, git.ChangeContext)

			require.Equal(t, tt.line, ansi.Strip(got))
			before, _, _ := strings.Cut(tt.line, tt.want)
			assert.True(t, strings.HasPrefix(got, before+"\x1b["), "the mark starts at the match: %q", got)
			assert.Contains(t, got, tt.want+"\x1b[", "and ends with it")
		})
	}
}

func TestSearch_MatchAcrossWrapIsMarked(t *testing.T) {
	lines := []git.DiffLine{{OldNum: 1, NewNum: 1, Content: strings.Repeat("word ", 40) + "end", ChangeType: git.ChangeContext}}
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": lines})
	m.modes.wrap = true
	m = send(t, m, keyRunes("/"), keyRunes(strings.Repeat("word ", 30)+"word"), tea.KeyMsg{Type: tea.KeyEnter})
	require.Len(t, m.search.matches, 1)

	rows := strings.Split(strings.TrimRight(m.renderDiff(), "\n"), "\n")
	require.Greater(t, len(rows), 1)
	assert.Contains(t, rows[0], "\x1b[7m")
	assert.Contains(t, rows[1], "\x1b[7m", "the part after the break is marked too")
}
