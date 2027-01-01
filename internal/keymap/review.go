package keymap

import "slices"

// Review mode's defaults: which actions it offers, in which help section, and
// the keys they start out on.

// defaultDescriptions returns the ordered help entries grouped by section.
func defaultDescriptions() []HelpEntry {
	return slices.Concat(navigationHelp, []HelpEntry{
		{ActionScrollRight, "scroll right / focus diff", "Navigation"},
		{ActionScrollCenter, "center viewport on cursor", "Navigation"},
		{ActionScrollTop, "align viewport top", "Navigation"},
		{ActionScrollBottom, "align viewport bottom", "Navigation"},
	}, diffScrollHelp, []HelpEntry{
		// file/hunk
		{ActionNextItem, "next file / search match", "File/Hunk"},
		{ActionPrevItem, "prev file / search match", "File/Hunk"},
		{ActionJumpFile, "jump to file", "File/Hunk"},
		{ActionNextHunk, "next hunk", "File/Hunk"},
		{ActionPrevHunk, "prev hunk", "File/Hunk"},
		{ActionOpenFileInEditor, "open focused file in $EDITOR", "File/Hunk"},

		// pane
		{ActionTogglePane, "toggle pane focus", SectionPane},
		{ActionFocusTree, "focus tree pane", SectionPane},
		{ActionFocusDiff, "focus diff pane", SectionPane},

		// search
		{ActionSearch, "search in diff", "Search"},

		// annotations
		{ActionConfirm, "annotate line / select file", "Annotations"},
		{ActionAnnotateFile, "annotate file", "Annotations"},
		{ActionDeleteAnnotation, "delete annotation", "Annotations"},
		{ActionAnnotList, "annotation list", "Annotations"},
		{ActionOpenEditor, "open annotation in $EDITOR", "Annotations"},
		{ActionAnnotationNewline, "line break while typing an annotation", "Annotations"},
		{ActionNextAnnotation, "next annotation (across files)", "Annotations"},
		{ActionPrevAnnotation, "previous annotation (across files)", "Annotations"},
		{ActionFlushOutput, "flush annotations to the output file", "Annotations"},
		{ActionSaveAs, "save annotations to a file (prompts for path)", "Annotations"},

		// view toggles
		{ActionToggleCollapsed, "toggle collapsed view", "View"},
		{ActionToggleCompact, "toggle compact diff view", "View"},
		{ActionToggleWrap, "toggle word wrap", "View"},
		{ActionToggleTree, "toggle tree pane", "View"},
		{ActionToggleLineNums, "toggle line numbers", "View"},
		{ActionToggleBlame, "toggle blame gutter", "View"},
		{ActionToggleWordDiff, "toggle word-diff highlighting", "View"},
		{ActionToggleHunk, "toggle hunk in collapsed", "View"},
		{ActionToggleUntracked, "untracked files: show or hide", "View"},
		{ActionMarkReviewed, "mark file as reviewed", "View"},
		{ActionFilterUnreviewed, "show unreviewed files", "View"},
		{ActionFilter, "filter files", "View"},
		{ActionThemeSelect, "theme selector", "View"},
		{ActionInfo, "show review info popup", "View"},
		{ActionReload, "reload diff from VCS", "View"},

		// stage plan
		{ActionStageMark, "mark hunk / selected lines / file for the commit", SectionStage},
		{ActionStageMarkFile, "mark whole file for the commit", SectionStage},
		{ActionVisualRange, "toggle line range selection", SectionStage},
		{ActionCommitWithPlan, "stage marked changes and open commit mode", SectionStage},
	}, modeHelp, []HelpEntry{
		// quit
		{ActionQuit, "quit", "Quit"},
		{ActionQuitDiscarding, "quit, discarding the annotations", "Quit"},
		{ActionHelp, "show help", "Quit"},
		{ActionDismiss, "dismiss / cancel", "Quit"},
	})
}

// defaultBindings returns the default key-to-action mapping.
func defaultBindings() map[string]Action {
	return withShared(map[string]Action{
		"P":         ActionJumpFile,
		"a":         ActionConfirm,
		"A":         ActionAnnotateFile,
		"d":         ActionDeleteAnnotation,
		"@":         ActionAnnotList,
		"ctrl+e":    ActionOpenEditor,
		"alt+enter": ActionAnnotationNewline,
		"}":         ActionNextAnnotation,
		"{":         ActionPrevAnnotation,
		"O":         ActionFlushOutput,
		"ctrl+s":    ActionSaveAs,
		"s":         ActionStageMark,
		"S":         ActionStageMarkFile,
		"c":         ActionCommitWithPlan,
		"v":         ActionToggleCollapsed,
		"C":         ActionToggleCompact,
		"B":         ActionToggleBlame,
		".":         ActionToggleHunk,
		" ":         ActionMarkReviewed,
		"F":         ActionFilterUnreviewed,
		"u":         ActionToggleUntracked,
		"f":         ActionFilter,
		"Q":         ActionQuitDiscarding,
		"i":         ActionInfo,
	})
}

// Default returns a Keymap with all default bindings.
func Default() *Keymap {
	return &Keymap{
		bindings:     defaultBindings(),
		descriptions: defaultDescriptions(),
	}
}
