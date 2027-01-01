package gitops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yousysadmin/igit/internal/git"
	"github.com/yousysadmin/igit/internal/patch"
)

// ApplyOpts tunes `git apply`.
type ApplyOpts struct {
	Cached  bool // apply to the index only
	Reverse bool // apply the patch backwards
}

// ApplyPatch feeds patchText to `git apply` on stdin. Nothing touches the disk
// besides the index or worktree git updates.
func (g *Git) ApplyPatch(ctx context.Context, patchText string, o ApplyOpts) error {
	args := []string{"apply", "--whitespace=nowarn"}
	if o.Cached {
		args = append(args, "--cached")
	}

	if o.Reverse {
		args = append(args, "--reverse")
	}

	args = append(args, "-")
	_, err := g.Run(ctx, git.RunOpts{RetryLocked: true, Stdin: strings.NewReader(patchText)}, args...)

	return err
}

// LineOp is what to do with a selection of diff lines.
type LineOp int

// Line operations. StageLines and UnstageLines move lines between the
// worktree diff and the index. DiscardLines reverts worktree lines.
const (
	StageLines LineOp = iota
	UnstageLines
	DiscardLines
)

// LineRequest selects lines of one file's raw diff (see StagingDiff).
type LineRequest struct {
	Raw     string // the diff the indices refer to
	Path    string // file path used in the rewritten patch header
	Indices []int  // patch line indices (patch.Patch.Lines) to include
	Op      LineOp
}

// ErrNoChangesSelected is returned when the selection holds no addition or
// deletion, so there is nothing to apply.
var ErrNoChangesSelected = errors.New("no changed lines selected")

// ErrTypeChange is returned for a line operation on a path whose type changed,
// a file that became a symlink for example. Git shows it as a deletion and an
// addition, and no part of that can be applied on its own.
var ErrTypeChange = errors.New("the file changed its type, stage or discard it as a whole")

// ApplyLines builds a partial patch from req and applies it: staging applies
// to the index, unstaging applies the reverse to the index, discarding
// applies the reverse to the worktree.
func (g *Git) ApplyLines(ctx context.Context, req LineRequest) error {
	p, err := patch.Parse(req.Raw)
	if err != nil {
		return fmt.Errorf("parse diff of %s: %w", req.Path, err)
	}

	if p.IsMultiFile() {
		return fmt.Errorf("%s: %w", req.Path, ErrTypeChange)
	}

	reverse := req.Op != StageLines
	opts := patch.TransformOpts{Reverse: reverse, FileNameOverride: req.Path, IncludedLineIndices: req.Indices}
	if keepHeader(p, req.Indices, reverse) {
		opts.FileNameOverride = ""
	}

	text := p.Transform(opts).FormatPlain()
	if text == "" {
		return ErrNoChangesSelected
	}

	return g.ApplyPatch(ctx, text, ApplyOpts{Cached: req.Op != DiscardLines, Reverse: reverse})
}

// keepHeader reports whether a partial patch keeps the header git wrote, which
// carries the mode of a created file and the two names of a rename. A patch that
// creates the file always does. One that removes the file does only when every
// change is selected, otherwise the file stays with the rest of its lines and
// the patch has to be a plain modification.
func keepHeader(p *patch.Patch, indices []int, reverse bool) bool {
	var created, deleted, renamed bool
	for _, line := range p.Header() {
		created = created || strings.HasPrefix(line, "new file mode ")
		deleted = deleted || strings.HasPrefix(line, "deleted file mode ")
		renamed = renamed || strings.HasPrefix(line, "rename from ")
	}

	switch {
	case renamed:
		return !reverse
	case created && !reverse, deleted && reverse:
		return true
	case !created && !deleted:
		return false
	}

	for i, line := range p.Lines() {
		if line.IsChange() && !slices.Contains(indices, i) {
			return false
		}
	}

	return true
}
