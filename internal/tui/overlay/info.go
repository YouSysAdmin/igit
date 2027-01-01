package overlay

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/textutil"
	"github.com/yousysadmin/igit/internal/tui/style"
)

const (
	infoPopupMaxWidth    = 90  // maximum popup width
	infoPopupMinWidth    = 30  // minimum popup width
	infoPopupWidthRatio  = 0.9 // fraction of terminal width used when below max
	infoPopupChromeLines = 4   // border (2) + top/bottom padding (2)
	infoPopupBorderPad   = 6   // border (2) + padding-left/right (4)
	infoHeightMargin     = 4   // leaves breathing room around the popup
	infoBodyIndent       = "  "
	infoDateFormat       = "2006-01-02"
	infoShortHashLen     = 12
	infoErrMaxLen        = 1000 // upper bound on rendered git-error text, raw stderr can be megabytes
)

// ANSI inline sequences kept local to avoid lipgloss full-reset leaking into the
// box background. buildStyles emits raw ANSI for colors and bold/italic toggles
// so continuation lines after wrap can re-emit the active attribute cleanly.
const (
	ansiBoldOn    = "\x1b[1m"
	ansiBoldOff   = "\x1b[22m"
	ansiItalicOn  = "\x1b[3m"
	ansiItalicOff = "\x1b[23m"
)

type infoOverlay struct {
	scroller

	spec InfoSpec
}

// renderedRow is the post-sanitize, post-truncate label/value pair built by
// buildDetailRows and consumed by renderDetailRow. value carries any
// muted-suffix already inlined as raw ANSI.
type renderedRow struct {
	label string
	value string
}

func (c *infoOverlay) open(spec InfoSpec) {
	c.spec = spec
	c.offset = 0
}

func (c *infoOverlay) render(ctx RenderCtx, mgr *Manager) string {
	popupWidth := c.popupWidth(ctx.Width)
	innerWidth := popupWidth - infoPopupBorderPad
	viewportHeight := c.viewportHeight(ctx.Height)

	content := c.buildContent(innerWidth, ctx.Resolver)

	first, last := c.window(len(content), viewportHeight)

	title := "info"
	if h := strings.TrimSpace(c.spec.HeaderText); h != "" {
		title = c.sanitizeInfoText(c.spec.HeaderText)
	}

	box := mgr.frame(ctx, style.StyleKeyInfoBox, popupWidth, title, content[first:last])

	if f := strings.TrimSpace(c.spec.FooterText); f != "" {
		box = mgr.injectBorderFooter(box, " "+c.sanitizeInfoText(c.spec.FooterText)+" ", edgeText(ctx, popupWidth))
	}

	return box
}

// popupWidth returns the computed popup width clamped between min/max.
func (c *infoOverlay) popupWidth(termWidth int) int {
	target := int(float64(termWidth) * infoPopupWidthRatio)
	w := min(target, infoPopupMaxWidth)

	return max(w, infoPopupMinWidth)
}

// viewportHeight returns the content height inside the popup box.
func (c *infoOverlay) viewportHeight(termHeight int) int {
	usable := termHeight - infoHeightMargin - infoPopupChromeLines

	return max(usable, 1)
}

// buildContent assembles the wrapped, padded content for the popup. Two
// optional sections render top-to-bottom: session info and the commit log. Each section that has nothing to show is skipped
// entirely (no header, no padding) so the popup never has dead space. A
// blank line separates the sections that do render. The total list of lines
// is then sliced by applyScroll using the overlay offset.
func (c *infoOverlay) buildContent(innerWidth int, resolver Resolver) []string {
	var out []string
	appendSection := func(section []string) {
		if len(section) == 0 {
			return
		}

		if len(out) > 0 {
			out = append(out, style.PadRight("", innerWidth))
		}

		out = append(out, section...)
	}
	appendSection(c.buildDetailRows(innerWidth, resolver))
	appendSection(c.buildCommitsSection(innerWidth, resolver))
	if len(out) == 0 {
		// Header+footer carry the popup's signal post-redesign. An empty body
		// is fine when both are populated (e.g. working-tree mode with no
		// filters, no commits applicable). A single padded
		// blank row keeps the box from collapsing visually.
		return []string{style.PadRight("", innerWidth)}
	}

	return out
}

// buildDetailRows renders the "details" section: the rows the caller passes
// in, typically the active filters, the compact options and the working
// directory. Returns nil when no row has content, which hides the section
// together with its header.
func (c *infoOverlay) buildDetailRows(innerWidth int, resolver Resolver) []string {
	muted := string(resolver.Color(style.ColorKeyMutedFg))
	reset := string(style.ResetFg)

	visible := make([]renderedRow, 0, len(c.spec.Rows))
	for _, row := range c.spec.Rows {
		label := c.sanitizeInfoText(row.Label)
		// row values can carry upstream-supplied text (raw git stderr in the
		// stats-unavailable row, --only/--include/--exclude flag values), so
		// cap them at the same limit as CommitsErr to keep popup rendering
		// bounded. Truncation runs after sanitize so the cap counts visible
		// runes, not stripped escapes.
		value := c.truncateForDisplay(c.sanitizeInfoText(row.Value), infoErrMaxLen)
		if label == "" || value == "" {
			continue
		}

		if suffix := c.sanitizeInfoText(row.MutedSuffix); suffix != "" {
			value += "  " + muted + c.truncateForDisplay(suffix, infoErrMaxLen) + reset
		}

		visible = append(visible, renderedRow{label: label, value: value})
	}

	if len(visible) == 0 {
		return nil
	}

	labelW := 0
	for _, row := range visible {
		if w := lipgloss.Width(row.label); w > labelW {
			labelW = w
		}
	}

	labelW = min(labelW, max(innerWidth/3, 1))

	out := []string{c.sectionHeader("details", innerWidth, resolver)}
	for _, row := range visible {
		out = append(out, c.renderDetailRow(row, detailRowLayout{
			labelW:     labelW,
			innerWidth: innerWidth,
			muted:      muted,
			reset:      reset,
		})...)
	}

	return out
}

// detailRowLayout carries the shared per-row layout values used by
// renderDetailRow. Bundled into a struct because the prior 6-positional shape
// (label, value, labelW, innerWidth, muted, reset) made silent reorder bugs
// possible (label/value and muted/reset are same-typed pairs).
type detailRowLayout struct {
	labelW     int
	innerWidth int
	muted      string
	reset      string
}

// renderDetailRow wraps a single label/value pair to innerWidth, returning
// padded lines. The first line carries a muted, label-width-padded label
// followed by two spaces of gutter. Continuation lines align under the value
// with whitespace of the same total width. Caller is responsible for upstream
// label-width computation across the rendered rows.
func (c *infoOverlay) renderDetailRow(row renderedRow, layout detailRowLayout) []string {
	prefix := layout.muted + style.PadRight(row.label, layout.labelW) + layout.reset + "  "
	contPrefix := strings.Repeat(" ", layout.labelW+2)
	valueWidth := max(layout.innerWidth-layout.labelW-2, 1)
	wrapped := c.wrapLine(row.value, valueWidth)
	out := make([]string, 0, len(wrapped))
	for i, line := range wrapped {
		if i == 0 {
			out = append(out, style.PadRight(prefix+line, layout.innerWidth))
			continue
		}

		out = append(out, style.PadRight(contPrefix+line, layout.innerWidth))
	}

	return out
}

// buildCommitsSection renders the commit-log section. Entirely hidden when
// CommitsApplicable is false - the mode reason already lives in the session
// section, so a "no commits in this mode" stub would be redundant.
// CommitsErr is rendered inside the section (one centered line) and takes
// precedence over the empty-list path. An empty list with no error renders
// "no commits in range" centered inside the section.
func (c *infoOverlay) buildCommitsSection(innerWidth int, resolver Resolver) []string {
	if !c.spec.CommitsApplicable {
		return nil
	}

	out := []string{c.sectionHeader(c.commitsHeaderText(), innerWidth, resolver)}
	switch {
	case !c.spec.CommitsLoaded:
		out = append(out, c.centeredMessage("loading commits…", innerWidth, true)...)

		return out
	case c.spec.CommitsErr != nil:
		// git errors carry raw stderr, which may contain newlines/tabs and be
		// megabytes long. Fields collapses all
		// whitespace runs into single spaces so the centered-message
		// single-line layout assumption holds, and truncate caps total length
		// so a hostile stderr cannot blow up popup rendering.
		msg := c.truncateForDisplay(strings.Join(strings.Fields(c.spec.CommitsErr.Error()), " "), infoErrMaxLen)
		out = append(out, c.centeredMessage(msg, innerWidth, true)...)

		return out
	case len(c.spec.Commits) == 0:
		out = append(out, c.centeredMessage("no commits in range", innerWidth, false)...)

		return out
	}

	for i, commit := range c.spec.Commits {
		if i > 0 {
			out = append(out, style.PadRight("", innerWidth))
		}

		out = append(out, c.renderCommit(commit, innerWidth, resolver)...)
	}

	return out
}

// commitsHeaderText returns the label for the commits section header. Returns
// a bare "commits" while the list is still loading (the count would display
// as "0" otherwise, which would mislead users into thinking there are no
// commits in the range). Includes the count and a "truncated" marker once
// loaded.
func (c *infoOverlay) commitsHeaderText() string {
	if !c.spec.CommitsLoaded {
		return "commits"
	}

	n := len(c.spec.Commits)
	if c.spec.Truncated {
		return fmt.Sprintf("commits (%d, truncated)", n)
	}

	return fmt.Sprintf("commits (%d)", n)
}

// sectionHeader produces a single bold accent-colored label line that marks
// the start of a section. No surrounding rule lines - the popup border and
// blank-line separators between sections give enough visual structure.
func (c *infoOverlay) sectionHeader(label string, innerWidth int, resolver Resolver) string {
	accent := string(resolver.Color(style.ColorKeyAccentFg))
	reset := string(style.ResetFg)

	return style.PadRight(accent+ansiBoldOn+label+ansiBoldOff+reset, innerWidth)
}

// renderCommit produces all wrapped, padded lines for a single commit.
func (c *infoOverlay) renderCommit(commit git.CommitInfo, innerWidth int, resolver Resolver) []string {
	var out []string

	accent := string(resolver.Color(style.ColorKeyAccentFg))
	muted := string(resolver.Color(style.ColorKeyMutedFg))
	reset := string(style.ResetFg)

	hash := c.shortHash(commit.Hash)
	date := commit.Date.Format(infoDateFormat)
	meta := accent + hash + reset
	if commit.Author != "" {
		meta += " " + muted + commit.Author + reset
	}

	if !commit.Date.IsZero() {
		meta += " " + muted + date + reset
	}

	for _, line := range c.wrapLine(meta, innerWidth) {
		out = append(out, style.PadRight(line, innerWidth))
	}

	if subject := strings.TrimSpace(commit.Subject); subject != "" {
		// wrap plain subject first, then re-emit bold on each continuation line
		// since ansi.Wrap does not preserve SGR attributes across inserted newlines.
		for _, line := range c.wrapLine(subject, innerWidth) {
			out = append(out, style.PadRight(ansiBoldOn+line+ansiBoldOff, innerWidth))
		}
	}

	if body := strings.TrimSpace(commit.Body); body != "" {
		out = append(out, style.PadRight("", innerWidth))
		bodyInner := max(innerWidth-len(infoBodyIndent), 1)
		for _, rawLine := range c.splitBodyLines(body) {
			if rawLine == "" {
				out = append(out, style.PadRight("", innerWidth))
				continue
			}

			for _, wrapped := range c.wrapLine(rawLine, bodyInner) {
				out = append(out, style.PadRight(infoBodyIndent+wrapped, innerWidth))
			}
		}
	}

	return out
}

// centeredMessage renders a one-line centered message, optionally italicized.
func (c *infoOverlay) centeredMessage(text string, innerWidth int, italic bool) []string {
	if italic {
		text = ansiItalicOn + text + ansiItalicOff
	}

	visual := lipgloss.Width(text)
	pad := max((innerWidth-visual)/2, 0)
	line := strings.Repeat(" ", pad) + text

	return []string{style.PadRight(line, innerWidth)}
}

// wrapLine wraps s to width and keeps its styling on every row. Lipgloss paints a
// tab as four cells but measures it as none, so tabs become spaces first.
func (c *infoOverlay) wrapLine(s string, width int) []string {
	return style.SGR{}.Wrap(strings.ReplaceAll(s, "\t", "    "), width)
}

// handleKey dispatches overlay keys: navigation updates offset, dismissal keys
// close the overlay. offset is clamped on the next render.
func (c *infoOverlay) handleKey(msg tea.KeyMsg, action keymap.Action) Outcome {
	if action == keymap.ActionInfo ||
		action == keymap.ActionDismiss ||
		action == keymap.ActionQuit ||
		msg.Type == tea.KeyEsc {
		return Outcome{Kind: OutcomeClosed}
	}

	c.handleScrollKey(msg, action)

	return Outcome{Kind: OutcomeNone}
}

// splitBodyLines splits the commit body into individual lines, normalizing CR/LF
// endings. Trailing blank lines are dropped so we don't emit dangling padding.
func (c *infoOverlay) splitBodyLines(body string) []string {
	lines := strings.Split(textutil.NormalizeNewlines(body), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	return lines
}

// shortHash returns the first infoShortHashLen runes of hash, or the
// full hash when shorter.
func (c *infoOverlay) shortHash(hash string) string {
	runes := []rune(hash)
	if len(runes) <= infoShortHashLen {
		return string(runes)
	}

	return string(runes[:infoShortHashLen])
}

// truncateForDisplay caps s at limit runes, appending an ellipsis sentinel
// when truncation occurs. Operates on runes (not bytes) so multi-byte UTF-8
// stays well-formed. Used for upstream-supplied error text whose length is
// not otherwise bounded (raw git stderr can be megabytes).
func (c *infoOverlay) truncateForDisplay(s string, limit int) string {
	if limit <= 0 {
		return ""
	}

	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}

	return string(runes[:limit]) + "… (truncated)"
}

// sanitizeInfoText neutralizes terminal-unsafe content before rendering values
// inside single-line info rows. Sanitization itself is delegated to
// git.SanitizeCommitText so all untrusted text in the overlay routes through
// one strip path with identical semantics (full ANSI CSI sequences, ESC,
// C0/DEL/C1 controls, git framing delimiters, invalid UTF-8). After stripping,
// each surviving LF or TAB is mapped to a single space so multi-line values
// (e.g. workdir paths copied with embedded newlines) render on one row.
// runs of LF/TAB therefore expand to runs of spaces, and repeated normal
// spaces inside paths or patterns are preserved as-is.
// Trailing/leading whitespace is stripped at the boundary.
func (c *infoOverlay) sanitizeInfoText(s string) string {
	s = git.SanitizeCommitText(s)
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}

		return r
	}, s)

	return strings.TrimSpace(s)
}
