package tui

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yousysadmin/igit/internal/git"
)

// streamCapture says which output of an interactive command is kept for the
// report shown once the alternate screen is back. Captured streams are still
// written to the terminal.
type streamCapture int

const (
	captureNone streamCapture = iota

	// captureStderr leaves stdout a tty, which an editor started by the command
	// needs.
	captureStderr

	// captureAll keeps stdout too. Git does not redirect a pre-push hook's
	// stdout to stderr, so its report would otherwise vanish with the screen.
	captureAll
)

// outputGrace is how long a finished command waits for its captured streams to
// close. A hook can leave a background process behind that holds them open.
const outputGrace = time.Second

// interactive is a command that takes over the terminal.
type interactive struct {
	name    string // operation name for hints, the busy guard and the error popup
	cmd     *exec.Cmd
	capture streamCapture
	cleanup func() // runs after the command exits or when it is refused, may be nil
}

// runInteractive hands the terminal to p and reports the result as a
// commitProcessDoneMsg. While another operation runs, p is refused with a hint.
func (c *CommitModel) runInteractive(p interactive) tea.Cmd {
	cleanup := func() {
		if p.cleanup != nil {
			p.cleanup()
		}
	}
	if !c.beginOp(p.name) {
		cleanup()

		return nil
	}

	var buf syncBuffer
	if p.capture != captureNone && p.cmd.Stderr == nil {
		p.cmd.Stderr = io.MultiWriter(os.Stderr, &buf)
	}

	if p.capture == captureAll && p.cmd.Stdout == nil {
		p.cmd.Stdout = io.MultiWriter(os.Stdout, &buf)
	}

	p.cmd.WaitDelay = outputGrace
	c.hint = p.name + " running"
	restore := c.mouseTracking

	return c.run(p.cmd, func(runErr error) tea.Msg {
		cleanup()

		return commitProcessDoneMsg{name: p.name, err: git.IgnoreWaitDelay(runErr), output: buf.String(), restoreMouse: restore}
	})
}

// syncBuffer collects the mirrored streams of one process. stdout and stderr
// write from different goroutines, so the buffer is locked.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p) // bytes.Buffer never fails on write

	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}
