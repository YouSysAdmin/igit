package main

import (
	"cmp"

	"github.com/yousysadmin/igit/internal/forge"
	"github.com/yousysadmin/igit/internal/session"
	"github.com/yousysadmin/igit/internal/textutil"
)

type histReq struct {
	opts        options
	annotations string
	gitRoot     string
	workDir     string
	files       []string
	request     forge.PullRequest // the pull or merge request under review, zero otherwise
}

// historyParams describes where a session's history lives and what identifies
// it. finalize writes with it and --resume lists with it. For non-git
// single-file --only mode the full file path is the header and the parent
// directory basename the history subdirectory.
func historyParams(r histReq) session.Params {
	histPath := cmp.Or(r.workDir, r.gitRoot)
	var histSubDir string
	if file, ok := session.StandaloneFile(r.gitRoot, r.opts.Review.Only); ok {
		histPath = file
		histSubDir = session.RepoLabel(r.gitRoot, r.workDir, r.opts.Review.Only)
	}

	return session.Params{
		Annotations:    r.annotations,
		Path:           histPath,
		Ref:            r.opts.scopeRef(),
		Staged:         r.opts.Review.Staged,
		GitRoot:        r.gitRoot,
		AnnotatedFiles: r.files,
		SubDir:         histSubDir,
		PR:             r.request.Number,
		PRKind:         r.request.ScopeKind(),
		Commit:         textutil.ShortSHA(r.request.HeadSHA),
	}
}

// historyService returns the history store configured by --history-dir and
// --history-max, or nil when the history is disabled.
func historyService(opts options) *session.Service {
	if opts.Review.HistoryMax <= 0 {
		return nil
	}

	svc := session.New(opts.Review.HistoryDir)
	svc.MaxEntries = opts.Review.HistoryMax

	return svc
}
