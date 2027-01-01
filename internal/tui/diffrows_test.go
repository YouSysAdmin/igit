package tui

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yousysadmin/igit/internal/git"
)

func TestSelectionRows(t *testing.T) {
	tests := []struct {
		name                       string
		anchor, cursor, rows, a, b int
	}{
		{name: "down", anchor: 1, cursor: 3, rows: 5, a: 1, b: 3},
		{name: "up", anchor: 3, cursor: 1, rows: 5, a: 1, b: 3},
		{name: "file row", anchor: 2, cursor: -1, rows: 5, a: 0, b: 2},
		{name: "past the end", anchor: 19, cursor: 0, rows: 1, a: 0, b: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, last := selectionRows(tt.anchor, tt.cursor, tt.rows)
			assert.Equal(t, [2]int{tt.a, tt.b}, [2]int{first, last})
		})
	}
}

func TestChangeBlock(t *testing.T) {
	lines := []git.DiffLine{contextRows("a", 1)[0], addedRow(2), addedRow(3), {ChangeType: git.ChangeDivider}}
	for idx, want := range map[int]bool{-1: false, 0: false, 1: true, 2: true, 3: false, 4: false} {
		first, last, ok := changeBlock(lines, idx)
		assert.Equal(t, want, ok, "row %d", idx)
		if ok {
			assert.Equal(t, [2]int{1, 2}, [2]int{first, last})
		}
	}
}

func TestDisplayRows_LeavesInputRaw(t *testing.T) {
	lines := []git.DiffLine{addedRow(1), {NewNum: 2, Content: "a\rb\r", ChangeType: git.ChangeAdd}}
	shown := displayRows(lines)
	assert.Equal(t, "a␍b", shown[1].Content)
	assert.Equal(t, "a\rb\r", lines[1].Content)
}
