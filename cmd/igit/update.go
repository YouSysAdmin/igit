package main

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/yousysadmin/igit/internal/update"
)

// updateSubcommandName is the positional word that runs the self-updater
// instead of starting the TUI.
const updateSubcommandName = "update"

// installedVersion is the released version of the running binary: the one a
// release build was stamped with, or the one the go tool recorded for a binary
// built by go install. Empty for a development build.
func installedVersion(revision string, info *debug.BuildInfo) string {
	if v, ok := update.Version(revision); ok {
		return v
	}

	if info == nil {
		return ""
	}

	v, _ := update.ModuleVersion(info.Main.Version)

	return v
}

// runUpdate reports the newest release with --check, and otherwise downloads it
// and replaces the running binary. current is the installed version. It is empty
// for a development build, which has nothing to compare, so it is told what the
// latest release is and updated on request.
func runUpdate(opts options, current string, out io.Writer, upd update.Updater) error {
	ctx := context.Background()

	if !opts.Check {
		if err := upd.Apply(ctx, current, out); err != nil {
			return fmt.Errorf("update igit: %w", err)
		}

		return nil
	}

	res, err := upd.Check(ctx, current)
	if err != nil {
		return fmt.Errorf("check for updates: %w", err)
	}

	_, _ = fmt.Fprintln(out, checkMessage(res))

	return nil
}

// checkMessage phrases a check result for the terminal.
func checkMessage(res update.Result) string {
	switch {
	case res.Current == "":
		return fmt.Sprintf("development build, latest release is v%s, run `igit update` to install it", res.Latest)
	case res.Newer:
		return fmt.Sprintf("igit v%s is out of date, v%s is available, run `igit update` to install it", res.Current, res.Latest)
	default:
		return fmt.Sprintf("igit v%s is up to date", res.Current)
	}
}
