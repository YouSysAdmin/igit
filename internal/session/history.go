package session

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yousysadmin/igit/internal/fsutil"
	"github.com/yousysadmin/igit/internal/git"
)

// Params holds parameters for saving a review history entry.
type Params struct {
	Annotations    string   // formatted annotations from Store.FormatOutput()
	Path           string   // full repo or file path
	Ref            string   // git ref (e.g. "master..HEAD") or empty
	Staged         bool     // whether --staged was used
	GitRoot        string   // git repo root, empty when git unavailable
	AnnotatedFiles []string // files with annotations, from Store.Files()
	SubDir         string   // history subdirectory name override, when empty, derived from Path
	PR             int      // pull or merge request number for a request review, 0 otherwise
	PRKind         string   // history scope prefix of that request, "pr" or "mr", empty means "pr"
	Commit         string   // commit the review is against, empty means the repository HEAD
}

// Service manages review history persistence: one entry per review scope
// (working tree, ref range or pull request) inside a per-repository directory.
type Service struct {
	baseDir    string // base history directory, empty = default (~/.config/igit/history/)
	MaxEntries int    // keep at most this many entries per repository directory, 0 = unlimited
}

// New creates a history service with the given base directory.
// If baseDir is empty, defaults to ~/.config/igit/history/. A leading "~" is
// expanded, the value can come from a config file no shell has read.
func New(baseDir string) *Service {
	return &Service{baseDir: fsutil.ExpandHome(baseDir)}
}

// Save stores the review of p's scope: the file is rewritten when the
// annotations changed, left alone when they did not, and removed when the
// session ended with no annotations. Older entries beyond MaxEntries are
// pruned. An entry an earlier version left at its own location is superseded,
// and removed only together with the review it holds. Errors are logged, never
// returned: this is a safety net that must not fail the process.
func (s *Service) Save(p Params) {
	dir := s.historyDir(p)
	if dir == "" {
		log.Printf("[WARN] history: cannot determine history directory")

		return
	}

	fname := filepath.Join(dir, ScopeName(p)+entryExt)
	if p.Annotations == "" {
		s.clear(p, fname)

		return
	}

	if prev, err := ReadEntry(fname); err == nil && prev.annotations == p.Annotations {
		return // nothing new to record
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("[WARN] history: create directory %s: %v", dir, err)

		return
	}

	now := time.Now()
	var buf strings.Builder
	fmt.Fprintf(&buf, "# Review: %s\n", now.Format(headerTimeLayout))
	fmt.Fprintf(&buf, "path: %s\n", p.Path)
	if p.Ref != "" {
		fmt.Fprintf(&buf, "refs: %s\n", p.Ref)
	}

	if p.PR > 0 {
		fmt.Fprintf(&buf, "pr: %d\n", p.PR)
	}

	if hash := reviewCommit(p); hash != "" {
		fmt.Fprintf(&buf, "commit: %s\n", hash)
	}

	buf.WriteString("\n" + annotationsMarker + "\n")
	buf.WriteString(p.Annotations)

	if diffOut := gitDiff(p); diffOut != "" {
		buf.WriteString(diffMarker + "\n")
		buf.WriteString(diffOut)
		if !strings.HasSuffix(diffOut, "\n") {
			buf.WriteString("\n")
		}
	}

	if err := fsutil.AtomicWriteFile(fname, []byte(buf.String())); err != nil {
		log.Printf("[WARN] history: write %s: %v", fname, err)

		return
	}

	s.prune(dir, fname)
}

// clear removes the entry of p's scope, the one an earlier version saved
// included: left behind it would come back with the next --resume.
func (s *Service) clear(p Params, fname string) {
	files := []string{fname}
	for _, e := range s.legacyEntries(p) {
		if e.Scope == ScopeName(p) {
			files = append(files, e.File)
		}
	}

	for _, file := range files {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("[WARN] history: remove %s: %v", file, err)
		}
	}
}

// reviewedExt marks the files that remember which commit a posted review of a
// request was on.
const reviewedExt = ".reviewed"

// MarkReviewed records the commit a review of p's request was posted on. It is
// kept apart from the entry, which goes away once its annotations are posted.
func (s *Service) MarkReviewed(p Params, commit string) {
	dir := s.historyDir(p)
	if dir == "" || commit == "" {
		return
	}

	fname := filepath.Join(dir, ScopeName(p)+reviewedExt)
	if err := fsutil.SaveFile(fname, []byte(commit+"\n")); err != nil {
		log.Printf("[WARN] history: write %s: %v", fname, err)

		return
	}

	s.prune(dir, fname)
}

// LastReviewed is the commit MarkReviewed recorded for p's request, empty when
// there is none.
func (s *Service) LastReviewed(p Params) string {
	dir := s.historyDir(p)
	if dir == "" {
		return ""
	}

	data, err := os.ReadFile(filepath.Join(dir, ScopeName(p)+reviewedExt)) //nolint:gosec // history files live under the user's own directory
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(data))
}

// maxScopeLen bounds the readable part of a ref scope, file systems limit names.
const maxScopeLen = 80

// ScopeName is the file name (without extension) of a scope's history entry:
// "pr-N" for a pull request, "mr-N" for a merge request, "worktree" or
// "worktree-staged" for the working tree, otherwise the ref range. Characters
// unsafe in a file name are replaced and a long range is cut. Either way a hash
// of the full range follows, so two ranges never share an entry.
func ScopeName(p Params) string {
	switch {
	case p.PR > 0:
		return fmt.Sprintf("%s-%d", cmp.Or(p.PRKind, "pr"), p.PR)
	case p.Ref == "" && p.Staged:
		return "worktree-staged"
	case p.Ref == "":
		return "worktree"
	}

	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_', r == '~', r == '^':
			return r
		}

		return '_'
	}, p.Ref)
	name = name[:min(len(name), maxScopeLen)]
	if name != p.Ref {
		name += "-" + shortHash(p.Ref)
	}

	return "ref-" + name
}

// shortHash tells apart names that read the same.
func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))

	return hex.EncodeToString(sum[:4])
}

// prune removes the oldest files of keep's kind in dir beyond MaxEntries, never
// keep itself, the one just written.
func (s *Service) prune(dir, keep string) {
	if s.MaxEntries <= 0 {
		return
	}

	names, err := filesWithExt(dir, filepath.Ext(keep))
	if err != nil || len(names) <= s.MaxEntries {
		return
	}

	type aged struct {
		name string
		mod  time.Time
	}
	files := make([]aged, 0, len(names))
	for _, n := range names {
		if n == keep {
			continue
		}

		info, statErr := os.Stat(n)
		if statErr != nil {
			continue
		}

		files = append(files, aged{n, info.ModTime()})
	}

	slices.SortFunc(files, func(a, b aged) int { return a.mod.Compare(b.mod) })
	excess := len(names) - s.MaxEntries
	for i := range min(excess, len(files)) {
		if err := os.Remove(files[i].name); err != nil {
			log.Printf("[WARN] history: prune %s: %v", files[i].name, err)
		}
	}
}

// filesWithExt lists the files of dir with the extension. The directory name
// comes from a repository and can hold glob characters, so it is read, not
// matched. A missing directory has no files.
func filesWithExt(dir, ext string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read directory: %w", err)
	}

	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ext {
			names = append(names, filepath.Join(dir, e.Name()))
		}
	}

	return names, nil
}

// historyDir returns the directory of p's repository. Repositories are told
// apart by path, not by name alone: two clones called "api" have nothing in
// common, and a draft of one must not be offered, or posted, in the other.
func (s *Service) historyDir(p Params) string {
	dir := s.legacyDir(p)
	if dir == "" || p.Path == "" {
		return dir
	}

	return dir + "-" + shortHash(p.Path)
}

// legacyDir is where earlier versions kept the history of p's repository, in a
// directory shared by every repository of that name.
func (s *Service) legacyDir(p Params) string {
	base := cmp.Or(s.baseDir, fsutil.ConfigPath("history"))
	if base == "" {
		return ""
	}

	name := "unknown"
	switch {
	case p.SubDir != "":
		name = p.SubDir
	case p.Path != "":
		name = filepath.Base(p.Path)
	}

	return filepath.Join(base, name)
}

// legacyEntries reads the entries an earlier version saved for p's repository.
// The directory is shared, so only the ones that recorded the same path count.
func (s *Service) legacyEntries(p Params) []Entry {
	dir := s.legacyDir(p)
	if dir == "" || p.Path == "" {
		return nil
	}

	names, err := filesWithExt(dir, entryExt)
	if err != nil {
		return nil
	}

	var entries []Entry
	for _, name := range names {
		e, rerr := ReadEntry(name)
		if rerr != nil || e.Path != p.Path {
			continue
		}

		// the name is the old, ambiguous one, the header says what it stands for
		kind, _, _ := strings.Cut(e.Scope, "-")
		e.Scope = ScopeName(Params{Ref: e.Ref, Staged: e.Scope == "worktree-staged", PR: e.PR, PRKind: kind})
		entries = append(entries, e)
	}

	return entries
}

// gitDiff returns the diff of the annotated files, empty when git is
// unavailable or fails. Files outside the repository are left out: git would
// refuse the whole command over one of them.
func gitDiff(p Params) string {
	if p.GitRoot == "" {
		return ""
	}

	var files []string
	for _, f := range p.AnnotatedFiles {
		if rel, ok := fsutil.RelInside(p.GitRoot, f); ok {
			files = append(files, rel)
		}
	}

	if len(files) == 0 {
		return ""
	}

	var args []string
	if p.Staged {
		args = append(args, "--cached")
	}

	if p.Ref != "" {
		args = append(args, p.Ref)
	}

	args = append(append(args, "--"), files...)

	out, err := git.NewRunner(p.GitRoot).Run(context.Background(), git.RunOpts{}, git.DiffArgs(args...)...)
	if err != nil {
		log.Printf("[WARN] history: %v", err)

		return ""
	}

	return out
}

// reviewCommit returns the commit the review is against: the one the caller
// named, otherwise the repository HEAD.
func reviewCommit(p Params) string {
	return cmp.Or(p.Commit, HeadCommit(p.GitRoot))
}

// HeadCommit returns the short hash of HEAD in gitRoot, "" when unavailable.
func HeadCommit(gitRoot string) string {
	if gitRoot == "" {
		return ""
	}

	out, err := git.NewRunner(gitRoot).Run(context.Background(), git.RunOpts{}, "rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}

	return strings.TrimSpace(out)
}
