package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"

	"github.com/yousysadmin/igit/internal/git"
)

func TestStatusBar_StaysOnOneRow(t *testing.T) {
	base := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
	base.stage.applicable = true
	states := map[string]func(Model) Model{
		"idle":   func(m Model) Model { return m },
		"search": func(m Model) Model { return send(t, m, keyRunes("/"), keyRunes(strings.Repeat("q", 190)+"END")) },
		"hint": func(m Model) Model {
			m.reload.hint = strings.Repeat("h", 300)

			return m
		},
	}
	for name, enter := range states {
		t.Run(name, func(t *testing.T) {
			for w := 40; w < 200; w++ {
				m := enter(send(t, base, tea.WindowSizeMsg{Width: w, Height: 20}))
				assert.Equal(t, 20, lipgloss.Height(m.View()), fmt.Sprint("width ", w))
				if name == "search" {
					assert.Contains(t, m.View(), "END", "the end being typed stays visible")
				}
			}
		})
	}
}

func TestMouse_ClearsHints(t *testing.T) {
	m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": contextRows("a", 20)})
	m.stage.hint, m.keys.hint = "marked", "unknown chord"
	m = send(t, m, tea.MouseMsg{X: 60, Y: 5, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})

	assert.Empty(t, m.stage.hint)
	assert.Empty(t, m.keys.hint)
}
