package style

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVisibleControls(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{name: "plain", in: "héllo 日本", want: "héllo 日本"},
		{name: "tab is kept", in: "a\tb", want: "a\tb"},
		{name: "escape", in: "\x1b[2J", want: "␛[2J"},
		{name: "bell, cr, nul, del", in: "\a\r\x00\x7f", want: "␇␍␀␡"},
		{name: "c1 and invalid utf-8", in: "\u009b\xff", want: "\ufffd\ufffd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, VisibleControls(tt.in)) })
	}
}

func TestPadRight(t *testing.T) {
	assert.Equal(t, "ab  ", PadRight("ab", 4))
	assert.Equal(t, "abcde", PadRight("abcde", 4))
	assert.Equal(t, 4, lipgloss.Width(PadRight("\x1b[31m日\x1b[39m", 4)))
}

func TestWrapWords(t *testing.T) {
	assert.Equal(t, []string{"aaa bbb", "ccc"}, WrapWords("aaa bbb ccc", 8))
	assert.Equal(t, []string{"one", "two"}, WrapWords("one\ntwo", 20))
	assert.Equal(t, []string{"toolongword", "x"}, WrapWords("toolongword x", 5))
	assert.Equal(t, []string{"a b"}, WrapWords("a b", 0))
	assert.Equal(t, []string{""}, WrapWords("", 10))
	assert.Equal(t, []string{""}, WrapWords("   ", 10))
}

func TestSGR_Wrap(t *testing.T) {
	rows := SGR{}.Wrap("\x1b[31mred words here\x1b[39m", 9)
	require.Len(t, rows, 2)
	assert.Equal(t, "red words", ansi.Strip(rows[0]))
	assert.Contains(t, rows[1], "\x1b[31m", "the color goes on after the break")
	assert.Equal(t, []string{"as is"}, SGR{}.Wrap("as is", 0))
}
