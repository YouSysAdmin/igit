package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/yousysadmin/igit/internal/tui/overlay"
)

// PickItem is one row of a PickList: ID comes back as the choice, Label is
// what the filter matches, Detail is the muted text after the label.
type PickItem struct {
	ID     string
	Label  string
	Detail string
}

// pickListChrome is the rows around the list: title, filter, two blanks, footer.
const pickListChrome = 5

// PickList is a small standalone bubbletea program that lets the user choose
// one item before the main TUI starts (for example the pull request to review
// when the current branch has none). Typing filters the rows, up/down or
// ctrl+p/ctrl+n move, enter picks, esc leaves with no choice.
type PickList struct {
	title   string
	items   []PickItem
	visible []int // indices into items that match the filter
	nav     overlay.ListNav
	input   textinput.Model
	chosen  string
	width   int
	height  int
}

// NewPickList builds the picker with every item visible.
func NewPickList(title string, items []PickItem) PickList {
	ti := textinput.New()
	ti.Placeholder = "type to filter"
	ti.Prompt = "/ "
	ti.Focus()
	p := PickList{title: title, items: items, input: ti, nav: overlay.NewListNav(pickListChrome), width: 80, height: 24}
	p.refilter()

	return p
}

// Chosen returns the picked item's ID, "" when the picker was canceled.
func (p PickList) Chosen() string { return p.chosen }

// Init starts the cursor blink of the filter input.
func (p PickList) Init() tea.Cmd { return textinput.Blink }

// Update handles keys: navigation, enter, esc. Everything else edits the filter.
func (p PickList) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
		p.nav.SetSize(len(p.visible), p.height)

		return p, nil
	case tea.KeyMsg:
		switch msg.Type { //nolint:exhaustive // the remaining keys edit the filter
		case tea.KeyEsc, tea.KeyCtrlC:
			return p, tea.Quit
		case tea.KeyEnter:
			if len(p.visible) > 0 {
				p.chosen = p.items[p.visible[p.nav.Cursor()]].ID

				return p, tea.Quit
			}

			return p, nil
		case tea.KeyUp, tea.KeyCtrlP:
			p.nav.MoveWrapping(-1)

			return p, nil
		case tea.KeyDown, tea.KeyCtrlN:
			p.nav.MoveWrapping(1)

			return p, nil
		}

		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		p.refilter()

		return p, cmd
	}

	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)

	return p, cmd
}

// refilter recomputes the visible rows for the current filter text and keeps
// the cursor on a valid row.
func (p *PickList) refilter() {
	q := strings.ToLower(strings.TrimSpace(p.input.Value()))
	p.visible = p.visible[:0]
	for i, it := range p.items {
		if q == "" || strings.Contains(strings.ToLower(it.Label+" "+it.Detail), q) {
			p.visible = append(p.visible, i)
		}
	}

	p.nav.SetSize(len(p.visible), p.height)
}

// View renders the title, the filter line and the visible rows with a cursor.
func (p PickList) View() string {
	bold := lipgloss.NewStyle().Bold(true)
	muted := lipgloss.NewStyle().Faint(true)
	var b strings.Builder
	b.WriteString(bold.Render(p.title))
	b.WriteString("\n")
	b.WriteString(p.input.View())
	b.WriteString("\n\n")
	if len(p.visible) == 0 {
		b.WriteString(muted.Render("  no matches"))
	}

	first, last := p.nav.Window()
	for i := first; i < last; i++ {
		it := p.items[p.visible[i]]
		marker := "  "
		if i == p.nav.Cursor() {
			marker = "> "
		}

		line := marker + it.Label
		if it.Detail != "" {
			line += "  " + muted.Render(it.Detail)
		}

		if i == p.nav.Cursor() {
			line = bold.Render(marker+it.Label) + strings.TrimPrefix(line, marker+it.Label)
		}

		b.WriteString(ansi.Truncate(line, p.width, ""))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(muted.Render(fmt.Sprintf("%d of %d  ·  enter pick  esc cancel  ↑/↓ move", len(p.visible), len(p.items))))

	return b.String()
}
