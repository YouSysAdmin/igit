package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
)

// send runs the messages through Update one after another and drops the commands.
func send(t *testing.T, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		got, ok := next.(Model)
		require.True(t, ok)
		m = got
	}

	return m
}

// contextRows returns n unchanged lines, "<prefix>1" and on.
func contextRows(prefix string, n int) []git.DiffLine {
	rows := make([]git.DiffLine, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, git.DiffLine{OldNum: i, NewNum: i, Content: fmt.Sprint(prefix, i), ChangeType: git.ChangeContext})
	}

	return rows
}

// addedRow returns the added line n with content "add<n>".
func addedRow(n int) git.DiffLine {
	return git.DiffLine{NewNum: n, Content: fmt.Sprint("add", n), ChangeType: git.ChangeAdd}
}

// openDiff returns a 120x30 model that shows the first of files with the focus on
// the diff.
func openDiff(t *testing.T, files []string, diffs map[string][]git.DiffLine) Model {
	t.Helper()
	m := testModel(files, diffs)
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m = send(t, m, m.loadFiles()())
	m = send(t, m, fileLoadedMsg{file: files[0], seq: m.file.loadSeq, lines: diffs[files[0]]})
	m.layout.focus = paneDiff
	m.layout.viewport.SetContent(m.renderDiff())

	return m
}

// screenRow returns the row of the plain screen that contains text, -1 when none
// does.
func screenRow(m Model, text string) int {
	for i, row := range strings.Split(ansi.Strip(m.View()), "\n") {
		if strings.Contains(row, text) {
			return i
		}
	}

	return -1
}
