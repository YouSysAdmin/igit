package keymap

import "maps"

// What both modes have in common: the keys that mean the same in either one and
// the help entries worded the same. A key or a wording that differs stays in
// review.go or commit.go.

// navigationHelp is what moving around means in both modes.
var navigationHelp = []HelpEntry{
	{ActionDown, "move cursor down", "Navigation"},
	{ActionUp, "move cursor up", "Navigation"},
	{ActionPageDown, "page down", "Navigation"},
	{ActionPageUp, "page up", "Navigation"},
	{ActionHalfPageDown, "half page down", "Navigation"},
	{ActionHalfPageUp, "half page up", "Navigation"},
	{ActionHome, "go to top", "Navigation"},
	{ActionEnd, "go to bottom", "Navigation"},
	{ActionScrollLeft, "scroll left", "Navigation"},
}

// diffScrollHelp are the actions that move the diff from either pane.
var diffScrollHelp = []HelpEntry{
	{ActionScrollDiffDown, "scroll diff down", "Navigation"},
	{ActionScrollDiffUp, "scroll diff up", "Navigation"},
	{ActionScrollDiffPageDown, "scroll diff one page down", "Navigation"},
	{ActionScrollDiffPageUp, "scroll diff one page up", "Navigation"},
	{ActionScrollDiffHalfPageDown, "scroll diff half a page down", "Navigation"},
	{ActionScrollDiffHalfPageUp, "scroll diff half a page up", "Navigation"},
}

// modeHelp is the entry of the key that leaves for the other mode.
var modeHelp = []HelpEntry{{ActionToggleMode, "switch between review and commit mode", SectionMode}}

// sharedBindings returns the keys that do the same in both modes.
func sharedBindings() map[string]Action {
	return map[string]Action{
		"j":      ActionDown,
		"k":      ActionUp,
		"down":   ActionDown,
		"up":     ActionUp,
		"pgdown": ActionPageDown,
		"pgup":   ActionPageUp,
		"ctrl+d": ActionHalfPageDown,
		"ctrl+u": ActionHalfPageUp,
		"home":   ActionHome,
		"end":    ActionEnd,
		"left":   ActionScrollLeft,
		"right":  ActionScrollRight,
		"J":      ActionScrollDiffDown,
		"K":      ActionScrollDiffUp,
		"n":      ActionNextItem,
		"N":      ActionPrevItem,
		"p":      ActionPrevItem,
		"]":      ActionNextHunk,
		"[":      ActionPrevHunk,
		"e":      ActionOpenFileInEditor,
		"tab":    ActionTogglePane,
		"h":      ActionFocusTree,
		"l":      ActionFocusDiff,
		"/":      ActionSearch,
		"enter":  ActionConfirm,
		"alt+g":  ActionToggleMode,
		"V":      ActionVisualRange,
		"w":      ActionToggleWrap,
		"t":      ActionToggleTree,
		"L":      ActionToggleLineNums,
		"W":      ActionToggleWordDiff,
		"q":      ActionQuit,
		"?":      ActionHelp,
		"T":      ActionThemeSelect,
		"R":      ActionReload,
		"esc":    ActionDismiss,
	}
}

// withShared returns the shared bindings together with a mode's own.
func withShared(own map[string]Action) map[string]Action {
	bindings := sharedBindings()
	maps.Copy(bindings, own)

	return bindings
}
