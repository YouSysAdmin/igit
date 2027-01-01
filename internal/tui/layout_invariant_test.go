package tui

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"

	"github.com/yousysadmin/igit/internal/annot"
	"github.com/yousysadmin/igit/internal/git"
)

// randomDiff returns up to 40 lines of every kind, with the content that is hard
// to measure: tabs, wide runes, control characters, long words.
func randomDiff(r *rand.Rand) []git.DiffLine {
	words := []string{"foo", "bar\tbaz", "日本語テスト", "a\x1b[2Jb\rc", strings.Repeat("long ", 30), "İx", strings.Repeat("z", 90)}
	count := r.IntN(40)
	lines := make([]git.DiffLine, 0, count)
	oldNum, newNum := 1, 1
	for range count {
		dl := git.DiffLine{Content: words[r.IntN(len(words))] + words[r.IntN(len(words))]}
		switch r.IntN(5) {
		case 0, 1:
			dl.OldNum, dl.NewNum, dl.ChangeType = oldNum, newNum, git.ChangeContext
			oldNum++
			newNum++
		case 2:
			dl.NewNum, dl.ChangeType = newNum, git.ChangeAdd
			newNum++
		case 3:
			dl.OldNum, dl.ChangeType = oldNum, git.ChangeRemove
			oldNum++
		default:
			dl.ChangeType = git.ChangeDivider
		}

		lines = append(lines, dl)
	}

	return lines
}

// Clicks, scrolling and the cursor all rely on the computed row count, so it has
// to match what is painted in every mode.
func TestLayout_PaintedRowsMatchComputedRows(t *testing.T) {
	keys := []tea.KeyMsg{
		{Type: tea.KeyEnd}, {Type: tea.KeyHome}, {Type: tea.KeyPgDown}, {Type: tea.KeyPgUp}, {Type: tea.KeyEnter}, {Type: tea.KeyEsc},
	}
	letters := strings.Fields("j k v w . ] [ L W } { V s d x n")
	keys = slices.Grow(keys, len(letters))
	for _, k := range letters {
		keys = append(keys, keyRunes(k))
	}

	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // a repeatable sequence, not a secret
		lines := randomDiff(r)
		m := openDiff(t, []string{"a.go"}, map[string][]git.DiffLine{"a.go": lines})
		m.stage.applicable = true
		m = send(t, m, tea.WindowSizeMsg{Width: 40 + r.IntN(90), Height: 8 + r.IntN(25)})

		for range 40 {
			key := keys[r.IntN(len(keys))]
			m = send(t, m, key)
			if len(lines) == 0 || m.annot.annotating {
				continue
			}

			if dl := lines[r.IntN(len(lines))]; r.IntN(10) == 0 && dl.ChangeType != git.ChangeDivider {
				m.store.Add(annot.Annotation{
					File: "a.go", Line: m.diffLineNum(dl), Type: string(dl.ChangeType),
					Comment: strings.Repeat("note\ttext ", 1+r.IntN(20)),
				})
				m.syncViewportToCursor()
			}

			computed := 0
			if m.hasFileRow() {
				computed = m.wrappedAnnotationLineCount(annotKeyFile)
			}

			hunks, set := m.findHunks(), m.buildAnnotationSet()
			for i := range lines {
				computed += m.hunkLineHeight(i, hunks, set)
			}

			painted := m.renderDiff()
			require.Equal(t, strings.Count(painted, "\n"), computed, "seed %d after %s", seed, key)

			m.invalidateRenderCaches()
			require.Equal(t, m.renderDiff(), painted, "seed %d after %s: a cached row is stale", seed, key)
		}
	}
}
