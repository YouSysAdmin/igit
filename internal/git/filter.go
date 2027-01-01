package git

import "fmt"

//go:generate moq -out mocks/diff_source.go -pkg mocks -skip-ensure -fmt goimports . DiffSource

// DiffSource is the local interface mirroring tui.DiffSource, exported for moq generation.
// contextLines controls how many lines of context surround each hunk in the diff output.
// 0 or values >= fullContextSentinel request full-file context (the igit default).
// Positive values below the sentinel request that many lines on each side. Context-only
// sources (e.g. FileReader, DirectoryReader, StdinReader) ignore this parameter since
// they have no hunks.
type DiffSource interface {
	ChangedFiles(ref string, staged bool) ([]FileEntry, error)
	FileDiff(req FileDiffRequest) ([]DiffLine, error)
}

// FilterSource wraps a diff source and lists only the files that pass the
// --include and --exclude prefixes, see PathFilter. FileDiff is not filtered.
type FilterSource struct {
	inner DiffSource
	keep  func(path string) bool
}

// NewFilterSource creates a FilterSource over inner.
func NewFilterSource(inner DiffSource, include, exclude []string) *FilterSource {
	return &FilterSource{inner: inner, keep: PathFilter(include, exclude)}
}

// ChangedFiles returns the files of the inner source that pass the filter.
func (f *FilterSource) ChangedFiles(ref string, staged bool) ([]FileEntry, error) {
	entries, err := f.inner.ChangedFiles(ref, staged)
	if err != nil {
		return nil, fmt.Errorf("path filter, changed files: %w", err)
	}

	filtered := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		if f.keep(e.Path) {
			filtered = append(filtered, e)
		}
	}

	return filtered, nil
}

// FileDiff passes req to the inner source unchanged.
func (f *FilterSource) FileDiff(req FileDiffRequest) ([]DiffLine, error) {
	lines, err := f.inner.FileDiff(req)
	if err != nil {
		return nil, fmt.Errorf("path filter, file diff %s: %w", req.Path, err)
	}

	return lines, nil
}
