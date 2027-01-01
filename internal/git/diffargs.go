package git

// DiffArgs returns the arguments every parsed `git diff` starts with, followed
// by extra. They pin what a user's configuration could change about the output:
// color, external diff drivers, blank context lines, and quoted paths.
func DiffArgs(extra ...string) []string {
	args := []string{
		"-c", "diff.suppressBlankEmpty=false", "-c", "core.quotepath=false",
		"diff", "--no-color", "--no-ext-diff",
	}

	return append(args, extra...)
}
