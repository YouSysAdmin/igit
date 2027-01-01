package overlay

import (
	"cmp"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const (
	errorBorderPad   = 4
	errorChromeLines = 7 // border (2) + padding (2) + blank (1) + footer (1) + the status bar below the popup (1)
)

var errorSize = popupSize{margin: 6, minW: 30, maxW: 100}

// ErrorSpec describes a scrollable message popup: Summary is the headline,
// Detail the full text (a git command's stderr, for example).
type ErrorSpec struct {
	Title   string
	Summary string
	Detail  string
}

type errorOverlay struct {
	scroller

	spec       ErrorSpec
	popupWidth int
}

func (e *errorOverlay) open(spec ErrorSpec) {
	e.spec = spec
	e.offset = 0
}

// handleKey scrolls with the navigation actions and closes on any other key.
func (e *errorOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	if e.handleScrollKey(msg, action) {
		return Outcome{Kind: OutcomeNone}
	}

	return Outcome{Kind: OutcomeClosed}
}

// plainOutput prepares process output for the popup: colors are stripped,
// CRLF pairs collapse to newlines, and of a line redrawn with carriage returns
// (a progress meter) only the final state remains. Indentation is kept so
// tracebacks and aligned hook reports stay readable.
func plainOutput(s string) string {
	s = ansi.Strip(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimRight(s, "\n")
	if !strings.Contains(s, "\r") {
		return s
	}

	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if _, after, ok := strings.CutLast(line, "\r"); ok {
			lines[i] = after
		}
	}

	return strings.Join(lines, "\n")
}

func (e *errorOverlay) render(ctx RenderCtx, mgr *Manager) string {
	e.popupWidth = errorSize.width(ctx.Width)
	width := e.popupWidth - errorBorderPad

	var body []string
	if e.spec.Summary != "" {
		removed := string(ctx.Resolver.Color(style.ColorKeyRemoveLineFg))
		for _, line := range e.wrapBody(e.spec.Summary, width) {
			body = append(body, removed+line+string(style.ResetFg))
		}

		body = append(body, "")
	}

	body = append(body, e.wrapBody(e.spec.Detail, width)...)

	first, last := e.window(len(body), max(ctx.Height-errorChromeLines, 1))
	parts := slices.Clone(body[first:last])
	muted := string(ctx.Resolver.Color(style.ColorKeyMutedFg))
	footer := "[any key] close"
	if len(body) > e.viewport {
		footer = "↑/↓ scroll · [esc] close"
	}

	parts = append(parts, "", muted+footer+string(style.ResetFg))

	return mgr.frame(ctx, style.StyleKeyInfoBox, e.popupWidth, cmp.Or(e.spec.Title, "error"), parts)
}

// wrapBody cuts process output into rows of at most width cells. Lipgloss paints
// a tab as four cells but measures it as none, so tabs become spaces first.
func (e *errorOverlay) wrapBody(text string, width int) []string {
	text = strings.ReplaceAll(plainOutput(text), "\t", "    ")

	return strings.Split(ansi.Hardwrap(text, width, true), "\n")
}
