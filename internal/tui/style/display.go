package style

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// SanitizeFilenameForDisplay strips characters that would break or spoof
// header and status-bar layout: C0/C1 controls, DEL, invalid UTF-8 replacement
// runes, and Unicode format/bidi controls. POSIX permits control bytes in file
// names, so every path-rendering surface must apply this before measuring or
// rendering a filename to preserve the single-row header invariant.
func SanitizeFilenameForDisplay(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7F, r >= 0x80 && r <= 0x9F:
			return -1
		case r == utf8.RuneError:
			return -1
		case r >= 0x200B && r <= 0x200F: // ZWSP, ZWNJ, ZWJ, LRM, RLM
			return -1
		case r >= 0x202A && r <= 0x202E: // bidi overrides + embeddings
			return -1
		case r >= 0x2066 && r <= 0x2069: // bidi isolates
			return -1
		case r == 0xFEFF: // BOM / ZWNBSP
			return -1
		}

		return r
	}, s)
}

// VisibleControls replaces every control character except the tab with a visible
// one-cell glyph, so text from a file or a service can be painted without the
// terminal acting on it. Tabs are left to the caller, which knows their width.
func VisibleControls(s string) string {
	if !strings.ContainsFunc(s, isControl) {
		return s
	}

	return strings.Map(func(r rune) rune {
		switch {
		case !isControl(r):
			return r
		case r < 0x20:
			return 0x2400 + r // the control pictures block mirrors C0
		case r == 0x7F:
			return 0x2421
		}

		return utf8.RuneError
	}, s)
}

// isControl reports whether a terminal may act on r. A byte that is not valid
// UTF-8 decodes to RuneError and counts as one: a terminal in an 8-bit mode
// reads 0x9B as the start of an escape sequence.
func isControl(r rune) bool {
	return (r < 0x20 && r != '\t') || (r >= 0x7F && r <= 0x9F) || r == utf8.RuneError
}

// TruncateLeftToWidth left-truncates s with a leading "..." so it fits in
// budget visual columns, preserving the meaningful end.
func TruncateLeftToWidth(s string, budget int) string {
	if lipgloss.Width(s) <= budget {
		return s
	}

	if budget <= 0 {
		return ""
	}

	// A wide character cut in half leaves one cell more than asked for, so the
	// cut moves on until the rest fits next to the ellipsis.
	for cut := ansi.StringWidth(s) - budget + 1; ; cut++ {
		tail := ansi.TruncateLeft(s, cut, "")
		if ansi.StringWidth(tail) < budget {
			return "…" + tail
		}
	}
}

// PadRight fills s with spaces up to width cells. Text that is already as wide
// is returned unchanged.
func PadRight(s string, width int) string {
	return s + strings.Repeat(" ", max(width-lipgloss.Width(s), 0))
}

// WrapWords breaks text into lines of at most width cells at word boundaries,
// keeping its own line breaks. A word longer than width stays whole on a line of
// its own. At least one line is returned.
func WrapWords(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}

	var out []string
	for para := range strings.SplitSeq(text, "\n") {
		line := ""
		for word := range strings.FieldsSeq(para) {
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= width:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}

		out = append(out, line)
	}

	return out
}
