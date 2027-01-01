package patch

// Patch is a parsed unified diff of one file.
type Patch struct {
	// header lines, e.g.
	//   diff --git a/filename b/filename
	//   index dcd3485..1ba5540 100644
	//   --- a/filename
	//   +++ b/filename
	header []string
	hunks  []*Hunk

	multiFile bool // another "diff --git" section follows the first hunk
}

// Transform returns a new patch with the selection and header rewrites in
// opts applied. The receiver is left unchanged.
func (p *Patch) Transform(opts TransformOpts) *Patch { return transform(p, opts) }

// FormatPlain returns the patch as text ready for `git apply`. A patch with no
// changes formats as the empty string.
func (p *Patch) FormatPlain() string { return formatPlain(p) }

// Lines returns every line of the patch: header lines, then each hunk's header
// and body. Indices into this slice are what TransformOpts.IncludedLineIndices
// and the Hunk* helpers refer to.
func (p *Patch) Lines() []*Line {
	lines := make([]*Line, 0, p.LineCount())
	for _, line := range p.header {
		lines = append(lines, &Line{Content: line, Kind: KindHeader})
	}

	for _, hunk := range p.hunks {
		lines = append(lines, hunk.allLines()...)
	}

	return lines
}

// HunkStartIdx returns the line index of the given hunk's header line.
func (p *Patch) HunkStartIdx(hunkIndex int) int {
	hunkIndex = clamp(hunkIndex, 0, len(p.hunks)-1)
	result := len(p.header)
	for i := range hunkIndex {
		result += p.hunks[i].lineCount()
	}

	return result
}

// ContainsChanges reports whether any hunk has an addition or deletion.
func (p *Patch) ContainsChanges() bool {
	for _, hunk := range p.hunks {
		if hunk.containsChanges() {
			return true
		}
	}

	return false
}

// LineCount returns the number of lines Lines would return.
func (p *Patch) LineCount() int {
	count := len(p.header)
	for _, hunk := range p.hunks {
		count += hunk.lineCount()
	}

	return count
}

// Header returns the lines before the first hunk.
func (p *Patch) Header() []string { return p.header }

// IsMultiFile reports whether the diff holds more than one file section. Git
// prints a type change (a file that became a symlink) as a deletion followed by
// an addition of the same path, and no subset of such a diff can be applied.
func (p *Patch) IsMultiFile() bool { return p.multiFile }

// HunkCount returns the number of hunks.
func (p *Patch) HunkCount() int { return len(p.hunks) }

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}

	return min(max(v, lo), hi)
}
