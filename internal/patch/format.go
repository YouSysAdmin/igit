package patch

import "strings"

// formatPlain writes the patch back as text. A patch without any change is
// empty: git rejects a patch made only of context.
func formatPlain(p *Patch) string {
	if !p.ContainsChanges() {
		return ""
	}

	var b strings.Builder
	for _, line := range p.header {
		b.WriteString(line)
		b.WriteByte('\n')
	}

	for _, hunk := range p.hunks {
		b.WriteString(hunk.formatHeaderLine())
		b.WriteByte('\n')
		for _, line := range hunk.bodyLines {
			b.WriteString(line.Content)
			b.WriteByte('\n')
		}
	}

	return b.String()
}
