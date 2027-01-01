package highlight

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/git"
)

func TestHighlighter_HighlightLines(t *testing.T) {
	h := New("monokai", true)

	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "package main", ChangeType: git.ChangeContext},
		{OldNum: 2, NewNum: 2, Content: "", ChangeType: git.ChangeContext},
		{OldNum: 3, NewNum: 3, Content: `import "fmt"`, ChangeType: git.ChangeContext},
		{OldNum: 4, NewNum: 4, Content: "", ChangeType: git.ChangeContext},
		{NewNum: 5, Content: "func main() {", ChangeType: git.ChangeAdd},
		{NewNum: 6, Content: `	fmt.Println("hello")`, ChangeType: git.ChangeAdd},
		{NewNum: 7, Content: "}", ChangeType: git.ChangeAdd},
	}

	result := h.HighlightLines("main.go", lines)
	require.NotNil(t, result)
	assert.Len(t, result, len(lines))

	// context lines should have ANSI codes
	assert.Contains(t, result[0], "\033[", "context line should contain ANSI escape")
	assert.Contains(t, result[0], "package")

	// added lines should have ANSI codes
	assert.Contains(t, result[4], "\033[", "added line should contain ANSI escape")
	assert.Contains(t, result[4], "func")
}

func TestHighlighter_HighlightLinesWithRemoved(t *testing.T) {
	h := New("monokai", true)

	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "package main", ChangeType: git.ChangeContext},
		{OldNum: 2, Content: `var x = "old"`, ChangeType: git.ChangeRemove},
		{NewNum: 2, Content: `var x = "new"`, ChangeType: git.ChangeAdd},
		{OldNum: 3, NewNum: 3, Content: "", ChangeType: git.ChangeContext},
	}

	result := h.HighlightLines("main.go", lines)
	require.NotNil(t, result)
	assert.Len(t, result, len(lines))

	// removed line should have ANSI codes
	assert.Contains(t, result[1], "\033[", "removed line should contain ANSI escape")
	assert.Contains(t, result[1], "old")

	// added line should have ANSI codes
	assert.Contains(t, result[2], "\033[", "added line should contain ANSI escape")
	assert.Contains(t, result[2], "new")
}

func TestHighlighter_HighlightLinesWithDivider(t *testing.T) {
	h := New("monokai", true)

	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "package main", ChangeType: git.ChangeContext},
		{Content: "~~~", ChangeType: git.ChangeDivider},
		{OldNum: 10, NewNum: 10, Content: `func foo() {}`, ChangeType: git.ChangeContext},
	}

	result := h.HighlightLines("main.go", lines)
	require.NotNil(t, result)
	assert.Len(t, result, len(lines))
	assert.Empty(t, result[1], "divider should have empty highlighted content")
}

func TestHighlighter_DisabledReturnsNil(t *testing.T) {
	h := New("monokai", false)
	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "package main", ChangeType: git.ChangeContext},
	}
	assert.Nil(t, h.HighlightLines("main.go", lines))
}

func TestHighlighter_UnknownFileReturnsNil(t *testing.T) {
	h := New("monokai", true)
	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "some data", ChangeType: git.ChangeContext},
	}
	assert.Nil(t, h.HighlightLines("data.unknownext12345", lines))
}

func TestHighlighter_EmptyLinesReturnsNil(t *testing.T) {
	h := New("monokai", true)
	assert.Nil(t, h.HighlightLines("main.go", nil))
	assert.Nil(t, h.HighlightLines("main.go", []git.DiffLine{}))
}

func TestHighlighter_DefaultStyle(t *testing.T) {
	h := New("", true)
	assert.Equal(t, "monokai", h.styleName)
}

func TestHighlighter_EnabledState(t *testing.T) {
	h := New("monokai", false)
	assert.False(t, h.enabled)
	h2 := New("monokai", true)
	assert.True(t, h2.enabled)
}

// verifies that syntax highlighting works correctly on files where all lines
// are ChangeContext (no-git file review mode).
func TestHighlighter_ContextOnlyFile(t *testing.T) {
	h := New("monokai", true)

	// simulate a Go file viewed in context-only mode (all lines are ChangeContext)
	lines := []git.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "package main", ChangeType: git.ChangeContext},
		{OldNum: 2, NewNum: 2, Content: "", ChangeType: git.ChangeContext},
		{OldNum: 3, NewNum: 3, Content: `import "fmt"`, ChangeType: git.ChangeContext},
		{OldNum: 4, NewNum: 4, Content: "", ChangeType: git.ChangeContext},
		{OldNum: 5, NewNum: 5, Content: "func main() {", ChangeType: git.ChangeContext},
		{OldNum: 6, NewNum: 6, Content: `	fmt.Println("hello")`, ChangeType: git.ChangeContext},
		{OldNum: 7, NewNum: 7, Content: "}", ChangeType: git.ChangeContext},
	}

	result := h.HighlightLines("main.go", lines)
	require.NotNil(t, result, "should produce highlighted output for context-only file")
	assert.Len(t, result, len(lines))

	// all non-empty lines should contain ANSI escape codes for syntax highlighting
	for i, hl := range result {
		if lines[i].Content != "" {
			assert.Contains(t, hl, "\033[", "line %d (%q) should have ANSI highlighting", i+1, lines[i].Content)
		}
	}

	// verify keywords are highlighted
	assert.Contains(t, result[0], "package", "should preserve keyword text")
	assert.Contains(t, result[4], "func", "should preserve keyword text")
}

func TestReconstructFiles(t *testing.T) {
	lines := []git.DiffLine{
		{Content: "line1", ChangeType: git.ChangeContext},
		{Content: "removed", ChangeType: git.ChangeRemove},
		{Content: "added", ChangeType: git.ChangeAdd},
		{Content: "~~~", ChangeType: git.ChangeDivider},
		{Content: "line2", ChangeType: git.ChangeContext},
	}

	h := New("monokai", true)
	newFile, oldFile := h.reconstructFiles(lines)

	assert.Equal(t, "line1\nadded\nline2\n", newFile)
	assert.Equal(t, "line1\nremoved\nline2\n", oldFile)
}

func TestWriteTokenANSI_PlainText(t *testing.T) {
	var b strings.Builder
	style := styles.Get("monokai")
	writeTokenANSI(&b, chroma.None, "hello", style)
	assert.Contains(t, b.String(), "hello")
}

func TestWriteTokenANSI_WithAttributes(t *testing.T) {
	style := styles.Get("monokai")

	t.Run("foreground color", func(t *testing.T) {
		var b strings.Builder
		// keyword tokens typically have foreground color in monokai
		writeTokenANSI(&b, chroma.Keyword, "func", style)
		result := b.String()
		assert.Contains(t, result, "\033[38;2;", "should contain RGB foreground")
		assert.Contains(t, result, "func")
		assert.Contains(t, result, "\033[39m", "should reset foreground")
	})

	t.Run("bold attribute", func(t *testing.T) {
		var b strings.Builder
		// use NameBuiltin which is typically bold in monokai
		writeTokenANSI(&b, chroma.GenericStrong, "strong", style)
		result := b.String()
		assert.Contains(t, result, "strong")
		// GenericStrong should be bold
		if strings.Contains(result, "\033[1m") {
			assert.Contains(t, result, "\033[22m", "bold should be reset")
		}
	})
}

func TestSetStyle(t *testing.T) {
	h := New("monokai", true)
	assert.Equal(t, "monokai", h.StyleName())

	ok := h.SetStyle("dracula")
	assert.True(t, ok)
	assert.Equal(t, "dracula", h.StyleName())
}

func TestSetStyle_unknownStyle(t *testing.T) {
	h := New("monokai", true)
	ok := h.SetStyle("nonexistent-style-xyz")
	assert.False(t, ok)
	assert.Equal(t, "monokai", h.StyleName(), "style should not change on failure")
}

func TestHighlighter_LongQuotedStringUsesStringColor(t *testing.T) {
	// a long Go quoted string must keep its string color, not fall back to error
	// 20k stays above the old backtracking cap and below Chroma's fixed 250ms rule timeout
	h := New("monokai", true)

	render := func(n int) string {
		content := `x := "` + strings.Repeat("a", n) + `"`
		got := h.HighlightLines("main.go", []git.DiffLine{{NewNum: 1, Content: content, ChangeType: git.ChangeContext}})
		require.Len(t, got, 1)

		return got[0]
	}

	fg := func(tt chroma.TokenType) string {
		c := styles.Get("monokai").Get(tt).Colour //nolint:misspell // chroma API uses British spelling

		return fmt.Sprintf("\033[38;2;%d;%d;%dm", c.Red(), c.Green(), c.Blue())
	}

	long := render(20000)
	assert.Contains(t, long, fg(chroma.LiteralString), "long literal must keep the string color")
	assert.NotContains(t, long, fg(chroma.Error), "long literal must not be painted as an error token")
}

func TestHighlighter_CarriageReturnKeepsLinesAligned(t *testing.T) {
	h := New("monokai", true)
	lines := []git.DiffLine{
		{ChangeType: git.ChangeContext, Content: "a := 1\rb := 2"},
		{ChangeType: git.ChangeAdd, Content: "c := 3\r"},
		{ChangeType: git.ChangeRemove, Content: "x := 4\r5"},
		{ChangeType: git.ChangeContext, Content: "last := 6"},
	}

	got := h.HighlightLines("a.go", lines)
	require.Len(t, got, len(lines))
	want := []string{"a := 1 b := 2", "c := 3", "x := 4 5", "last := 6"}
	for i := range got {
		assert.Equal(t, want[i], ansi.Strip(got[i]))
	}

	assert.Equal(t, "c := 3\r", lines[1].Content, "the diff itself is not touched")
}
