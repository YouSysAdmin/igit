package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/gitops"
	"github.com/yousysadmin/igit/internal/patch"
	"github.com/yousysadmin/igit/internal/tui/style"
)

// stagingState is the diff currently shown in the diff pane: which file and
// side, the raw patch it was built from, and the mapping between displayed
// rows and patch line indices that line operations need.
type stagingState struct {
	spec        gitops.DiffSpec // what is loaded, Path == "" means nothing
	raw         string
	viewToPatch []int // display row -> patch line index (Patch.Lines)
	hunks       int
	binary      bool

	mode       selectMode // how the diff cursor selects lines
	anchor     int        // range start row for selectRange
	restoreRow int        // cursor row to restore after a line operation reloads the diff, -1 = none

	// flippedRow is the key of the list row whose other side the user switched
	// to, "" while every row shows its own side.
	flippedRow string
}

// installRaw parses a raw diff into display lines, feeds them to the embedded
// diff model and records the row-to-patch mapping.
func (c *CommitModel) installRaw(spec gitops.DiffSpec, raw string) {
	restoreRow := c.staging.restoreRow
	c.staging.spec = spec
	c.staging.raw = raw
	lines, mapping, hunks, binary := rawToDiffLines(raw)
	c.staging.viewToPatch = mapping
	c.staging.hunks = hunks
	c.staging.binary = binary
	c.staging.mode = selectLine
	c.staging.restoreRow = -1
	c.diff.setHeaderNote("")
	// review annotations are keyed by worktree line numbers. Only the unstaged
	// side of a worktree diff shares that numbering
	c.diff.setPaneAnnotationsHidden(spec.Cached)
	view := fmt.Sprintf("worktree:%t:%s", spec.Cached, spec.Path)
	if c.installDiffLines(view, spec.Path, spec.OrigPath, lines) && restoreRow >= 0 {
		c.diff.setPaneCursor(restoreRow)
	}
}

// installDiffLines hands lines to the embedded review model through its own
// file-loaded path so highlighting, widths and cursor reset behave as in
// review mode. view names the content: when the pane already shows it, the
// cursor stays where it was and refreshed is true.
func (c *CommitModel) installDiffLines(view, path, orig string, lines []git.DiffLine) (refreshed bool) {
	refreshed = view != "" && view == c.paneView && len(lines) > 0 && c.diff.paneRowCount() > 0
	row := c.diff.paneCursor()
	c.paneView = view
	c.entryFiles = nil
	next, _ := c.diff.handleFileLoaded(fileLoadedMsg{file: path, oldName: orig, seq: c.diff.nextPaneLoad(), lines: lines})
	c.setDiff(next)
	c.diff.focusPaneDiff()
	if refreshed {
		c.diff.setPaneCursor(row)
	}

	return refreshed
}

// clearDiff empties the diff pane.
func (c *CommitModel) clearDiff() {
	c.nextPaneSeq()
	c.staging = stagingState{restoreRow: -1}
	c.hist.note = ""
	c.diff.setHeaderNote("")
	c.diff.setPaneAnnotationsHidden(false)
	c.installDiffLines("", "", "", nil)
}

// rawToDiffLines converts a raw unified diff into the review model's DiffLine
// rows. Header lines and "\ No newline" markers are hidden. hunk headers become
// divider rows. mapping[i] is the patch line index of display row i (-1 for a
// divider). A binary diff yields one placeholder row.
func rawToDiffLines(raw string) (lines []git.DiffLine, mapping []int, hunks int, binary bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil, 0, false
	}

	p, err := patch.Parse(raw)
	if err != nil {
		return []git.DiffLine{{ChangeType: git.ChangeContext, Content: "(cannot parse diff: " + err.Error() + ")", IsPlaceholder: true}}, []int{-1}, 0, false
	}

	if p.HunkCount() == 0 {
		if strings.Contains(raw, "Binary files") || strings.Contains(raw, "GIT binary patch") {
			return []git.DiffLine{{ChangeType: git.ChangeContext, Content: "(binary file)", IsBinary: true}}, []int{-1}, 0, true
		}

		return nil, nil, 0, false
	}

	views := p.ViewLines()
	lines = make([]git.DiffLine, 0, len(views))
	mapping = make([]int, 0, len(views))
	for _, v := range views {
		line, ok := git.DiffLineFromPatch(v)
		if !ok {
			continue
		}

		lines = append(lines, line)
		if line.ChangeType == git.ChangeDivider {
			mapping = append(mapping, -1)
			continue
		}

		mapping = append(mapping, v.PatchIdx)
	}

	return lines, mapping, p.HunkCount(), false
}

// patchFile is one file section of a multi-file patch.
type patchFile struct {
	display string // path shown in the divider, "old -> new" for a rename
	path    string // path the syntax highlighter is keyed by
	raw     string
}

// splitPatchFiles cuts a patch into its per-file sections.
func splitPatchFiles(raw string) []patchFile {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	lines := strings.Split(raw, "\n")
	var out []patchFile
	start := -1
	for i, line := range lines {
		if !strings.HasPrefix(line, "diff --git ") {
			continue
		}

		if start >= 0 {
			out = append(out, patchSection(lines[start:i]))
		}

		start = i
	}

	if start >= 0 {
		out = append(out, patchSection(lines[start:]))
	}

	return out
}

// patchSection builds one section from its lines, reading the paths out of the
// header. Only the header is scanned, so body lines starting with "--" cannot
// be mistaken for path markers.
func patchSection(lines []string) patchFile {
	var oldPath, newPath string
	deleted := false
	for _, line := range lines {
		if strings.HasPrefix(line, "@@") {
			break
		}

		name, value, _ := strings.Cut(line, " ")
		switch {
		case name == "---":
			oldPath = trimPatchPath(value)
		case name == "+++":
			newPath = trimPatchPath(value)
		case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
			oldPath = unquotePath(strings.TrimPrefix(value, "from "))
		case strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
			newPath = unquotePath(strings.TrimPrefix(value, "to "))
		case strings.HasPrefix(line, "deleted file mode "):
			deleted = true
		}
	}

	if oldPath == "" && newPath == "" {
		oldPath, newPath = gitHeaderPaths(lines[0])
	}

	if deleted {
		newPath = ""
	}

	f := patchFile{path: newPath, display: newPath, raw: strings.Join(lines, "\n")}
	switch {
	case newPath == "":
		f.path, f.display = oldPath, oldPath+" (deleted)"
	case oldPath != "" && oldPath != newPath:
		f.display = oldPath + " -> " + newPath
	}

	f.display = style.SanitizeFilenameForDisplay(f.display)

	return f
}

// unquotePath undoes the C-style quoting git puts around a path with special
// characters. Its escapes are a subset of Go's.
func unquotePath(p string) string {
	if !strings.HasPrefix(p, `"`) {
		return p
	}

	if out, err := strconv.Unquote(p); err == nil {
		return out
	}

	return p
}

// trimPatchPath strips the a/ or b/ prefix git puts on diff paths, and maps
// /dev/null to the empty string. Git ends an unquoted path that contains a
// space with a tab.
func trimPatchPath(p string) string {
	p = unquotePath(strings.TrimRight(p, "\t\r"))
	if p == "/dev/null" {
		return ""
	}

	if len(p) > 2 && (strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/")) {
		return p[2:]
	}

	return p
}

// gitHeaderPaths reads both paths out of a "diff --git a/x b/y" line, the only
// source for a binary file section. Unquoted paths may contain spaces, which
// makes the line ambiguous in general. Renames name their paths elsewhere, so
// here both sides are the same path and the line splits in the middle.
func gitHeaderPaths(header string) (oldPath, newPath string) {
	rest, ok := strings.CutPrefix(header, "diff --git ")
	if !ok {
		return "", ""
	}

	if quoted, err := strconv.QuotedPrefix(rest); err == nil {
		return trimPatchPath(quoted), trimPatchPath(strings.TrimPrefix(rest[len(quoted):], " "))
	}

	if mid := len(rest) / 2; len(rest)%2 == 1 && rest[mid] == ' ' {
		if oldPath, newPath = trimPatchPath(rest[:mid]), trimPatchPath(rest[mid+1:]); oldPath == newPath {
			return oldPath, newPath
		}
	}

	fields := strings.Fields(rest)
	if len(fields) != 2 {
		return "", ""
	}

	return trimPatchPath(fields[0]), trimPatchPath(fields[1])
}
