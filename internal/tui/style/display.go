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
