package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/gitops"
	"github.com/yousysadmin/igit/internal/keymap"
	"github.com/yousysadmin/igit/internal/textutil"
	"github.com/yousysadmin/igit/internal/tui/overlay"
	"github.com/yousysadmin/igit/internal/tui/sidepane"
	"github.com/yousysadmin/igit/internal/tui/style"
)

// fileRow is the side-pane row payload for one file in one section.
type fileRow struct {
	file   gitops.StatusEntry
	staged bool // row lives in the Staged section
}

// rebuildRows regenerates the files list from the current status, keeping the
// cursor on the same section/path when it still exists.
func (c *CommitModel) rebuildRows() {
	var rows []sidepane.ListRow
	add := func(title, prefix string, files []gitops.StatusEntry, staged bool) {
		if len(files) == 0 {
			return
		}

		rows = append(rows, sidepane.ListRow{Text: fmt.Sprintf("%s (%d)", title, len(files)), Section: true})
		for _, f := range files {
			mark := f.ShortStatus()
			rows = append(rows, sidepane.ListRow{
				Key:         prefix + f.Path,
				Text:        f.Path,
				Prefix:      c.statusMark(f, staged),
				PlainPrefix: mark + " ",
				Meta:        fileRow{file: f, staged: staged},
			})
		}
	}
	add("Conflicts", "c:", c.scoped(c.status.Conflicted()), false)
	add("Staged", "s:", c.scoped(c.status.Staged()), true)
	add("Unstaged", "u:", c.scoped(c.status.Unstaged()), false)
	c.list.SetRowsInSection(rows)
}

// scoped drops the files the session's file filter (--include, --exclude,
// --only) rejects. Without a filter it returns files unchanged.
func (c *CommitModel) scoped(files []gitops.StatusEntry) []gitops.StatusEntry {
	if c.filter == nil {
		return files
	}

	kept := make([]gitops.StatusEntry, 0, len(files))
	for _, f := range files {
		if c.filter(f.Path) {
			kept = append(kept, f)
		}
	}

	return kept
}

// statusMark renders the two-letter status in a section color: staged in the
// add color, untracked muted, conflicts in the remove color, unstaged in the
// modify color.
func (c *CommitModel) statusMark(f gitops.StatusEntry, staged bool) string {
	var key style.ColorKey
	switch {
	case f.Conflict:
		key = style.ColorKeyRemoveLineFg
	case f.Untracked:
		key = style.ColorKeyMutedFg
	case staged:
		key = style.ColorKeyAddLineFg
	default:
		key = style.ColorKeyModifyLineFg
	}

	fg := c.diff.resolver.Color(key)
	if fg == "" {
		return f.ShortStatus() + " "
	}

	return string(fg) + f.ShortStatus() + string(style.ResetFg) + " "
}

// cursorFile returns the file under the side-pane cursor.
func (c *CommitModel) cursorFile() (fileRow, bool) {
	row, ok := c.list.Cursor()
	if !ok {
		return fileRow{}, false
	}

	fr, ok := row.Meta.(fileRow)

	return fr, ok
}

// specFor returns the diff request for a row: staged rows show the index
// diff, untracked files a diff against nothing, everything else the worktree
// diff.
func specFor(fr fileRow) gitops.DiffSpec {
	spec := gitops.DiffSpec{Path: fr.file.Path}
	switch {
	case fr.staged:
		spec.Cached = true
		spec.OrigPath = fr.file.OrigPath
	case fr.file.Untracked:
		spec.Untracked = true
	}

	return spec
}

// loadDiffForCursor (re)loads the diff pane for the current row. An empty list
// clears the pane. A row switched to its other side with the staged view key
// stays there while that side has changes, moving to another row ends it.
func (c *CommitModel) loadDiffForCursor() tea.Cmd {
	fr, ok := c.cursorFile()
	if !ok {
		c.clearDiff()
		c.leaveDiffPane()

		return nil
	}

	if c.staging.flippedRow != "" {
		row, _ := c.list.Cursor()
		if flipped, ok := flipSide(fr, specFor(fr)); ok && row.Key == c.staging.flippedRow {
			return c.loadDiff(flipped)
		}

		c.staging.flippedRow = ""
	}

	return c.loadDiff(specFor(fr))
}

// flipSide returns the request for the other side of the file spec shows. ok is
// false when that side has no changes.
func flipSide(fr fileRow, spec gitops.DiffSpec) (flipped gitops.DiffSpec, ok bool) {
	if fr.file.Untracked || fr.file.Conflict {
		return spec, false
	}

	if spec.Cached {
		return gitops.DiffSpec{Path: fr.file.Path}, fr.file.HasUnstaged()
	}

	return gitops.DiffSpec{Path: fr.file.Path, OrigPath: fr.file.OrigPath, Cached: true}, fr.file.HasStaged()
}

func (c *CommitModel) handleKey(msg tea.KeyMsg) tea.Cmd {
	c.hint = ""
	action := c.keymap.Resolve(msg.String())
	if c.overlay.Active() {
		if c.overlay.Kind() == overlay.KindThemeSelect {
			return c.forwardToDiff(msg) // the theme selector is driven by the embedded review model
		}

		return c.handleOverlayKey(msg, action)
	}

	if c.diff.paneSearching() {
		return c.forwardToDiff(msg) // the search prompt owns every key, as in review mode
	}

	if cmd, ok := c.handleGlobalNav(action); ok {
		return cmd
	}

	switch action {
	case keymap.ActionQuit:
		return tea.Quit
	case keymap.ActionHelp:
		c.overlay.OpenHelp(c.buildHelpSpec())

		return nil
	case keymap.ActionReload:
		c.hint = "refreshing"

		return c.Refresh()
	case keymap.ActionStageAll, keymap.ActionUnstageAll:
		return c.stageAll(action == keymap.ActionStageAll)
	case keymap.ActionOpenFileInEditor:
		return c.openInEditor()
	case keymap.ActionToggleStagedView, keymap.ActionTogglePane, keymap.ActionSearch, keymap.ActionToggleTree,
		keymap.ActionThemeSelect, keymap.ActionFocusTree, keymap.ActionFocusDiff,
		keymap.ActionToggleWrap, keymap.ActionToggleLineNums, keymap.ActionToggleWordDiff:
		return c.handlePaneAction(action)
	case keymap.ActionCommit, keymap.ActionCommitEditor, keymap.ActionAmend, keymap.ActionStash,
		keymap.ActionPush, keymap.ActionPull, keymap.ActionFetch, keymap.ActionAbortOrContinue:
		return c.handleRepoAction(action)
	case keymap.ActionTabFiles, keymap.ActionTabBranches, keymap.ActionTabLog, keymap.ActionTabStash,
		keymap.ActionNextTab, keymap.ActionPrevTab:
		return c.handleTabAction(action)
	default: // pane-specific actions below
	}

	if c.focus == focusDiff {
		return c.handleDiffKey(action)
	}

	if c.tab != tabFiles {
		return c.handleHistoryKey(action)
	}

	return c.handleFilesKey(action)
}

// handlePaneAction covers focus, side pane visibility, the diff side, search,
// the theme selector and the display toggles: the view actions shared with
// review mode, all answered whichever pane has the focus.
func (c *CommitModel) handlePaneAction(action keymap.Action) tea.Cmd {
	switch action { //nolint:exhaustive // only the pane actions reach here
	case keymap.ActionToggleStagedView:
		return c.toggleStagedView()
	case keymap.ActionTogglePane:
		return c.togglePane()
	case keymap.ActionSearch:
		return c.startSearch()
	case keymap.ActionToggleTree:
		c.toggleSidePane()
	case keymap.ActionThemeSelect:
		c.diff.openThemeSelector()
	case keymap.ActionFocusTree:
		c.showSidePane()
		c.focus = focusSide
		c.clearSelection()
	case keymap.ActionFocusDiff:
		return c.focusDiffPane()
	case keymap.ActionToggleWrap, keymap.ActionToggleLineNums, keymap.ActionToggleWordDiff:
		c.applyDiffViewToggle(action)
	}

	return nil
}

// applyDiffViewToggle flips a display mode of the diff pane. Review mode honors
// these from either pane, so commit mode does too and the status lamp follows
// wherever the focus is.
func (c *CommitModel) applyDiffViewToggle(action keymap.Action) {
	next, _ := c.diff.handleViewToggle(action)
	c.setDiff(next)
}

// handleRepoAction routes the repository-wide actions: commit flows, the
// stash menu and sync.
func (c *CommitModel) handleRepoAction(action keymap.Action) tea.Cmd {
	if c.busy != "" {
		c.hint = c.busy + " in progress, wait for it to finish"

		return nil
	}

	switch action { //nolint:exhaustive // only the repo actions reach here
	case keymap.ActionCommit:
		return c.prepareCommitPrompt(false)
	case keymap.ActionCommitEditor:
		return c.commitInEditor("")
	case keymap.ActionAmend:
		c.openAmendMenu()

		return nil
	case keymap.ActionStash:
		c.openStashMenu()

		return nil
	}

	return c.handleSyncAction(action)
}

// forwardToDiff hands a key to the embedded review model's own key handler.
// Used while a popup owned by that model (the theme selector) is open.
func (c *CommitModel) forwardToDiff(msg tea.KeyMsg) tea.Cmd {
	next, cmd := c.diff.handleKey(msg)
	c.setDiff(next)

	return cmd
}

// stageAll stages (or unstages) every visible file: git add -A / git reset
// without a file filter, the visible paths when --include/--exclude/--only
// narrow the Files tab. Staging marks a conflict resolved as it stands, markers
// included, so that is confirmed first.
func (c *CommitModel) stageAll(stage bool) tea.Cmd {
	if c.tab != tabFiles {
		c.hint = "staging works on the Files tab"

		return nil
	}

	if !stage && c.status.InProgress.Active() {
		// `git reset` drops every merge stage and the MERGE_HEAD with them,
		// leaving a tree that can be neither resolved nor aborted
		c.hint = "unstage all would destroy the " + string(c.status.InProgress.State) + " state, undo one file at a time or abort with " + legendKey(c.keymap, keymap.ActionAbortOrContinue)

		return nil
	}

	if stage {
		if n := len(c.scoped(c.status.Conflicted())); n > 0 {
			c.pending = pendingAction{id: "stage-all"}
			c.overlay.OpenConfirm(overlay.ConfirmSpec{ID: "stage-all", Title: "stage all", Danger: true, Body: fmt.Sprintf(
				"%d conflicted %s will be marked resolved as they stand, conflict markers included. Stage all?", n, textutil.Plural(n, "file", "files"))})

			return nil
		}

		return c.runStageAll()
	}

	unborn := c.status.Head.Unborn
	if c.filter == nil {
		return c.runOp("unstage all", func(ctx context.Context) error { return c.repo.UnstageAll(ctx, unborn) })
	}

	var paths []string
	for _, f := range c.scoped(c.status.Staged()) {
		paths = append(paths, f.StagedPaths()...)
	}

	if len(paths) == 0 {
		c.hint = "nothing to unstage in the current file scope"

		return nil
	}

	return c.runOp("unstage all", func(ctx context.Context) error { return c.repo.UnstageFiles(ctx, paths, unborn) })
}

// runStageAll stages every visible file, conflicts included.
func (c *CommitModel) runStageAll() tea.Cmd {
	if c.filter == nil {
		return c.runOp("stage all", func(ctx context.Context) error { return c.repo.StageAll(ctx) })
	}

	var paths []string
	for _, f := range c.scoped(append(c.status.Conflicted(), c.status.Unstaged()...)) {
		paths = append(paths, f.Path)
	}

	if len(paths) == 0 {
		c.hint = "nothing to stage in the current file scope"

		return nil
	}

	return c.runOp("stage all", func(ctx context.Context) error { return c.repo.StageFiles(ctx, paths) })
}

// handleGlobalNav covers the navigation that works whatever pane has focus,
// as in review mode: hunk jumps and diff scrolling act on the diff pane,
// next/prev item moves the side pane list. ok is false for other actions.
func (c *CommitModel) handleGlobalNav(action keymap.Action) (tea.Cmd, bool) {
	switch action {
	case keymap.ActionNextHunk, keymap.ActionPrevHunk:
		return c.hunkNav(action == keymap.ActionNextHunk), true
	case keymap.ActionScrollDiffDown:
		c.diff.scrollDiffViewportLine(wheelStep)

		return nil, true
	case keymap.ActionScrollDiffUp:
		c.diff.scrollDiffViewportLine(-wheelStep)

		return nil, true
	case keymap.ActionNextItem, keymap.ActionPrevItem:
		if len(c.diff.paneSearchMatches()) > 0 {
			// with an active search n/N walk the matches, as in review mode
			next, _ := c.diff.handleFileOrSearchNav(action == keymap.ActionNextItem)
			c.setDiff(next)

			return nil, true
		}

		move := keymap.ActionDown
		if action == keymap.ActionPrevItem {
			move = keymap.ActionUp
		}

		return c.moveSide(move), true
	default:
		return nil, false
	}
}

// hunkNav jumps to the next or previous hunk of the diff pane. With
// --cross-file-hunks a jump that cannot move (last hunk, or an empty diff)
// steps the side list to the adjacent file and lands on its first (or last)
// hunk once the diff arrives, as review mode does across the file tree. Entry
// lists (commits, branches, stashes) are never stepped this way.
func (c *CommitModel) hunkNav(forward bool) tea.Cmd {
	before := c.diff.paneCursor()
	if c.diff.paneRowCount() > 0 {
		next, _ := c.diff.handleHunkNav(forward)
		c.setDiff(next)

		if c.diff.paneCursor() != before {
			return nil
		}
	}

	if !c.crossFileHunks || (c.tab != tabFiles && c.hist.detail == nil) {
		return nil
	}

	move := keymap.ActionDown
	if !forward {
		move = keymap.ActionUp
	}

	jump := forward
	c.diff.setPaneHunkJump(&jump)
	cmd := c.moveSide(move)
	if cmd == nil { // already on the last (first) file
		c.diff.setPaneHunkJump(nil)
	}

	return cmd
}

// handleFilesKey dispatches actions while the side pane is focused.
func (c *CommitModel) handleFilesKey(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionDown, keymap.ActionUp, keymap.ActionPageDown, keymap.ActionPageUp,
		keymap.ActionHalfPageDown, keymap.ActionHalfPageUp, keymap.ActionHome, keymap.ActionEnd:
		return c.moveSide(action)
	case keymap.ActionConfirm, keymap.ActionScrollRight:
		return c.focusDiffPane()
	case keymap.ActionStageToggle, keymap.ActionStageHunk:
		return c.toggleStageFile()
	case keymap.ActionDiscardChanges:
		c.openDiscardMenu()

		return nil
	case keymap.ActionDismiss, "":
		return nil
	default:
		c.hint = unavailableHere(action)

		return nil
	}
}

// unavailableHere explains a key that does nothing where it was pressed. An
// action the branches tab owns says so instead of claiming it does not exist.
func unavailableHere(action keymap.Action) string {
	if branchTabActions[action] {
		return strings.ReplaceAll(string(action), "_", " ") + " works on the Branches tab"
	}

	return "commit mode: " + string(action) + " is not implemented yet"
}

// branchTabActions are the actions only the branches tab serves.
var branchTabActions = map[keymap.Action]bool{
	keymap.ActionRename:      true,
	keymap.ActionMerge:       true,
	keymap.ActionRebase:      true,
	keymap.ActionReset:       true,
	keymap.ActionSetUpstream: true,
}

// handleDiffKey dispatches actions while the diff pane is focused. Movement
// reuses the review model's cursor logic.
func (c *CommitModel) handleDiffKey(action keymap.Action) tea.Cmd {
	if cmd, ok := c.handleSelectionKey(action); ok {
		return cmd
	}

	if c.diff.handleDiffMovement(action) {
		return nil
	}

	switch action {
	case keymap.ActionScrollLeft:
		c.diff.handleHorizontalScroll(-1)
	case keymap.ActionScrollRight:
		c.diff.handleHorizontalScroll(1)
	case keymap.ActionDismiss:
		if c.staging.mode != selectLine {
			c.clearSelection()

			return nil
		}

		c.showSidePane()
		c.focus = focusSide
		c.diff.syncViewportToCursor()
	case keymap.ActionConfirm:
		if c.browsableEntry() {
			return c.browseEntryFiles()
		}

		c.hint = unavailableHere(action)
	case "":
	default:
		c.hint = unavailableHere(action)
	}

	return nil
}

// browsableEntry reports whether the diff pane shows a whole commit or stash
// whose files can be listed.
func (c *CommitModel) browsableEntry() bool {
	return (c.tab == tabLog || c.tab == tabStash) && c.hist.detail == nil
}

// browseEntryFiles opens the file list of the entry shown in the diff pane
// and hands the focus to it.
func (c *CommitModel) browseEntryFiles() tea.Cmd {
	c.showSidePane()
	c.focus = focusSide
	c.clearSelection()

	return c.enterDetail()
}

// togglePane switches focus between the side pane and the diff, as tab does in
// review mode. A hidden side pane is shown again on the way back.
func (c *CommitModel) togglePane() tea.Cmd {
	if c.focus == focusDiff {
		c.showSidePane()
		c.focus = focusSide
		c.clearSelection()
		c.diff.syncViewportToCursor()

		return nil
	}

	return c.focusDiffPane()
}

// startSearch opens the review model's search prompt on the diff pane.
func (c *CommitModel) startSearch() tea.Cmd {
	if c.diff.paneRowCount() == 0 {
		c.hint = "no diff to search"

		return nil
	}

	c.focus = focusDiff
	c.clearSelection()

	return c.diff.startSearch()
}

// focusDiffPane moves keyboard focus to the diff pane when it shows something.
func (c *CommitModel) focusDiffPane() tea.Cmd {
	if c.diff.paneRowCount() == 0 {
		c.hint = "no diff to navigate"

		return nil
	}

	c.focus = focusDiff

	return nil
}

// toggleStageFile stages an unstaged/untracked/conflicted row or unstages a
// staged row.
func (c *CommitModel) toggleStageFile() tea.Cmd {
	fr, ok := c.cursorFile()
	if !ok {
		return nil
	}

	if fr.file.Conflict {
		// staging a conflict marks it resolved, which is a decision rather than
		// a toggle: offer the sides instead of picking one silently
		c.openResolveMenu(fr.file)

		return nil
	}

	path := fr.file.Path
	if fr.staged {
		unborn := c.status.Head.Unborn
		if c.status.InProgress.Active() {
			// a file staged during a merge may be a resolved conflict, undoing
			// that should bring the conflict back rather than freeze it
			return c.runOp("unstage "+path, func(ctx context.Context) error { return c.repo.UnstageDuringMerge(ctx, fr.file, unborn) })
		}

		return c.runOp("unstage "+path, func(ctx context.Context) error { return c.repo.UnstageFiles(ctx, fr.file.StagedPaths(), unborn) })
	}

	return c.runOp("stage "+path, func(ctx context.Context) error { return c.repo.StageFiles(ctx, []string{path}) })
}

// toggleStagedView switches the diff pane between the unstaged and staged side
// of the current file when both exist.
func (c *CommitModel) toggleStagedView() tea.Cmd {
	if c.tab != tabFiles {
		c.hint = "the staged view belongs to the Files tab"

		return nil
	}

	fr, ok := c.cursorFile()
	if !ok || fr.file.Untracked || fr.file.Conflict {
		return nil
	}

	own := specFor(fr)
	spec := c.staging.spec
	if spec.Path != fr.file.Path {
		spec = own
	}

	spec, ok = flipSide(fr, spec)
	if !ok {
		c.hint = "file has changes on one side only"

		return nil
	}

	c.staging.flippedRow = ""
	if spec.Cached != own.Cached {
		row, _ := c.list.Cursor()
		c.staging.flippedRow = row.Key
	}

	return c.loadDiff(spec)
}

// openDiscardMenu offers the discard scopes that make sense for the row.
func (c *CommitModel) openDiscardMenu() {
	fr, ok := c.cursorFile()
	if !ok {
		return
	}

	var items []overlay.MenuItem
	switch {
	case fr.file.Untracked:
		items = append(items, overlay.MenuItem{Key: 'd', Label: "delete untracked file", ID: "unstaged"})
	case fr.file.Conflict:
		items = append(items, overlay.MenuItem{Key: 'a', Label: "reset file to HEAD (drop both sides)", ID: "all"})
	default:
		if fr.file.HasUnstaged() {
			items = append(items, overlay.MenuItem{Key: 'u', Label: "discard unstaged changes", ID: "unstaged"})
		}

		items = append(items, overlay.MenuItem{Key: 'a', Label: "discard all changes (index and worktree)", ID: "all"})
	}

	c.pending = pendingAction{file: fr.file}
	c.overlay.OpenMenu(overlay.MenuSpec{Title: "discard " + fr.file.Path, Items: items})
}

// openResolveMenu offers the ways to settle one unmerged path.
func (c *CommitModel) openResolveMenu(f gitops.StatusEntry) {
	c.pending = pendingAction{id: "resolve", file: f}
	c.overlay.OpenMenu(overlay.MenuSpec{Title: "resolve " + f.Path, Items: []overlay.MenuItem{
		{Key: 'r', Label: "mark resolved as it stands", ID: "resolve-mark"},
		{Key: 'o', Label: "take our side whole", ID: "resolve-ours"},
		{Key: 't', Label: "take their side whole", ID: "resolve-theirs"},
	}})
}

// handleResolveMenu settles a conflict the way the menu chose.
func (c *CommitModel) handleResolveMenu(choice string) (tea.Cmd, bool) {
	path := c.pending.file.Path
	switch choice {
	case "resolve-mark":
		return c.runOp("resolve "+path, func(ctx context.Context) error { return c.repo.StageFiles(ctx, []string{path}) }), true
	case "resolve-ours":
		return c.runOp("resolve "+path+" as ours", func(ctx context.Context) error { return c.repo.ResolveConflict(ctx, path, true) }), true
	case "resolve-theirs":
		return c.runOp("resolve "+path+" as theirs", func(ctx context.Context) error { return c.repo.ResolveConflict(ctx, path, false) }), true
	}

	return nil, false
}

// handleOverlayKey routes a key into the open overlay.
func (c *CommitModel) handleOverlayKey(msg tea.KeyMsg, action keymap.Action) tea.Cmd {
	return c.handleOverlayOutcome(c.overlay.HandleKey(msg, action))
}

// handleOverlayOutcome acts on what a key or a click did in the open overlay.
func (c *CommitModel) handleOverlayOutcome(out overlay.Outcome) tea.Cmd {
	switch out.Kind {
	case overlay.OutcomeMenuChosen:
		return c.handleMenuChoice(out.MenuChoice)
	case overlay.OutcomeConfirmed:
		return c.handleConfirmed(out.ConfirmID)
	case overlay.OutcomeClosed:
		c.pending = pendingAction{}
	case overlay.OutcomePromptSubmitted:
		return c.handlePromptSubmitted(out.PromptID, out.PromptValue)
	case overlay.OutcomePromptEditor:
		return c.handlePromptEditor(out.PromptID, out.PromptValue)
	case overlay.OutcomeNone, overlay.OutcomeAnnotationChosen, overlay.OutcomeThemePreview,
		overlay.OutcomeThemeConfirmed, overlay.OutcomeThemeCanceled, overlay.OutcomeFileChosen:
	}

	return nil
}

// handleMenuChoice acts on a menu item: amend variants run directly, discard
// scopes go through a confirmation popup, history menus have their own handler.
func (c *CommitModel) handleMenuChoice(choice string) tea.Cmd {
	if cmd, ok := c.handleHistoryMenu(choice); ok {
		return cmd
	}

	if cmd, ok := c.handlePushMenu(choice); ok {
		return cmd
	}

	if cmd, ok := c.handleResolveMenu(choice); ok {
		return cmd
	}

	if cmd, ok := c.handleRegionMenu(choice); ok {
		return cmd
	}

	if cmd, ok := c.handleInProgressMenu(choice); ok {
		return cmd
	}

	switch choice {
	case "amend-keep":
		c.pending = pendingAction{id: "amend"}
		c.overlay.OpenConfirm(overlay.ConfirmSpec{ID: "amend", Title: "amend",
			Body: "Amend HEAD with the staged changes and keep its message?"})

		return nil
	case "amend-edit":
		return c.prepareCommitPrompt(true)
	}

	if c.pending.file.Path == "" {
		return nil
	}

	scope := gitops.DiscardUnstaged
	body := "Discard the unstaged changes to " + c.pending.file.Path + "?"
	if choice == "all" {
		scope = gitops.DiscardAll
		body = "Discard every change to " + c.pending.file.Path + " (index and worktree)?"
	}

	if c.pending.file.Untracked {
		body = "Delete the untracked file " + c.pending.file.Path + "?"
	}

	c.pending.scope = scope
	c.pending.id = "discard"
	c.overlay.OpenConfirm(overlay.ConfirmSpec{ID: c.pending.id, Title: "discard", Body: body, Danger: true})

	return nil
}

// handleConfirmed runs the action the confirmation was armed for.
func (c *CommitModel) handleConfirmed(id string) tea.Cmd {
	p := c.pending
	c.pending = pendingAction{}
	switch id {
	case "discard-lines":
		return c.applyLines("discard lines", p.lines)
	case "stage-all":
		return c.runStageAll()
	case "amend":
		opts := c.commitOpts(true)
		opts.NoEdit = true

		return c.commitWith("", opts)
	}

	if cmd, ok := c.handleHistoryConfirmed(id, p); ok {
		return cmd
	}

	if id != "discard" || p.file.Path == "" {
		return nil
	}

	unborn := c.status.Head.Unborn

	return c.runOp("discard "+p.file.Path, func(ctx context.Context) error {
		return c.repo.Discard(ctx, p.file, p.scope, unborn)
	})
}

// editorFile returns the repository path the editor key acts on: the file under
// the cursor of the Files tab or of a commit's file list. It explains itself
// when the side pane shows no files.
func (c *CommitModel) editorFile() (string, bool) {
	if c.tab == tabFiles {
		fr, ok := c.cursorFile()

		return fr.file.Path, ok
	}

	if c.hist.detail == nil {
		c.hint = "no file selected to edit"

		return "", false
	}

	row, ok := c.hist.files.Cursor()

	return row.Key, ok
}

// openInEditor opens the current file in $EDITOR and refreshes on return.
func (c *CommitModel) openInEditor() tea.Cmd {
	path, ok := c.editorFile()
	if !ok {
		return nil
	}

	if c.editor == nil {
		c.hint = "no editor configured"

		return nil
	}

	line := 1
	if c.focus == focusDiff {
		if dl, ok := c.diff.cursorDiffLine(); ok && dl.NewNum > 0 {
			line = dl.NewNum
		}
	}

	if c.repoRoot != "" {
		path = filepath.Join(c.repoRoot, path)
	}

	cmd, err := c.editor.SourceCommand(path, line)
	if err != nil {
		c.hint = "cannot open editor: " + err.Error()

		return nil
	}

	return c.runInteractive(interactive{name: opEditor, cmd: cmd})
}
