package editor

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/carvalhosauro/mdit/internal/doc"
	"github.com/carvalhosauro/mdit/internal/theme"
)

func pointerModel(src string, w, h int) Model {
	m := New(doc.NewFromString(src), theme.DefaultDark(), nil)
	m.SetSize(w, h)
	return m
}

// cellOf finds the viewport cell where text is drawn.
func cellOf(t *testing.T, m Model, text string) (x, y int) {
	t.Helper()
	for y, ln := range strings.Split(ansi.Strip(m.View()), "\n") {
		if i := strings.Index(ln, text); i >= 0 {
			return ansi.StringWidth(ln[:i]), y
		}
	}
	t.Fatalf("%q not on screen:\n%s", text, ansi.Strip(m.View()))
	return 0, 0
}

func TestPress_MovesCursorToTheClickedWord(t *testing.T) {
	src := "top\n\nSome **bold** text with [a label](dest.md) and target here\n\n" +
		"- one\n- [x] two target\n\n| a | b |\n|---|---|\n| x | ação target |\n\n```go\nx := target\n```\n"
	lines := strings.Split(src, "\n")
	for _, line := range []int{2, 5, 9, 12} {
		m := pointerModel(src, 70, 30)
		// Occurrences come in order; look below the previous ones.
		var x, y, seen int
		for row, ln := range strings.Split(ansi.Strip(m.View()), "\n") {
			if i := strings.Index(ln, "target"); i >= 0 {
				if seen == indexOf([]int{2, 5, 9, 12}, line) {
					x, y = ansi.StringWidth(ln[:i]), row
				}
				seen++
			}
		}
		if target := m.Press(x+2, y, false); target != "" {
			t.Fatalf("line %d: click followed %q", line, target)
		}
		wantCol := len([]rune(lines[line][:strings.Index(lines[line], "target")])) + 2
		if got := m.Cursor(); got != (doc.Position{Line: line, Col: wantCol}) {
			t.Errorf("line %d: cursor %+v, want col %d", line, got, wantCol)
		}
		if row, _ := m.CursorViewportRowCol(); row != y {
			t.Errorf("line %d: caret on row %d, clicked %d", line, row, y)
		}
	}
}

func indexOf(xs []int, x int) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

func TestPress_FollowsRenderedLinks(t *testing.T) {
	src := "top\n\nword [two words](dest.md) then [[note|alias]] and https://x.io/a.\n\n" +
		"| k | v |\n|---|---|\n| 1 | [video](https://y.io) |\n"
	cases := map[string]string{
		"two": "dest.md", "words": "dest.md", " words": "dest.md", "alias": "note",
		"https": "https://x.io/a", "video": "https://y.io", "word ": "", " then": "",
	}
	for text, want := range cases {
		m := pointerModel(src, 80, 20)
		x, y := cellOf(t, m, text)
		if got := m.Press(x, y, false); got != want {
			t.Errorf("click on %q: target %q, want %q", text, got, want)
		}
	}
}

func TestPress_RawLinkNeedsModifier(t *testing.T) {
	m := pointerModel("see [x](dest.md)", 40, 5)
	if got := m.Press(5, 0, false); got != "" {
		t.Fatalf("plain click followed %q", got)
	}
	if got := m.Press(5, 0, true); got != "dest.md" {
		t.Fatalf("modified click got %q", got)
	}
}

func TestPress_ZenKeepsTheDocumentStill(t *testing.T) {
	m := pointerModel("one\n\ntwo [l](n.md)\n", 40, 5)
	m.SetZen(true)
	x, y := cellOf(t, m, "two")
	m.Press(x, y, false)
	if m.Cursor() != (doc.Position{}) {
		t.Errorf("zen click moved the cursor to %+v", m.Cursor())
	}
	x, y = cellOf(t, m, "l")
	if got := m.Press(x, y, false); got != "n.md" {
		t.Errorf("zen link click got %q", got)
	}
}

func TestDrag_SelectsAcrossBlocks(t *testing.T) {
	m := pointerModel("alpha beta\n\ngamma delta\n", 40, 10)
	m.Press(6, 0, false)
	m.Drag(5, 2)
	m.Release()
	if got := m.SelectedText(); got != "beta\n\ngamma" {
		t.Fatalf("selected %q", got)
	}
	m.Press(0, 0, false)
	m.Release()
	if m.HasSelection() {
		t.Fatal("a plain click should clear the selection")
	}
}

func TestScrollBy_LeavesTheCursor(t *testing.T) {
	m := pointerModel(strings.Repeat("line\n\n", 50), 40, 10)
	m.ScrollBy(7)
	if m.Scroll() != 7 || m.Cursor() != (doc.Position{}) {
		t.Fatalf("scroll %d cursor %+v", m.Scroll(), m.Cursor())
	}
	m.ScrollBy(-100)
	if m.Scroll() != 0 {
		t.Fatalf("scroll %d", m.Scroll())
	}
}

func TestPress_UntouchedTableWidgetDoesNotDirty(t *testing.T) {
	m := pointerModel("| a | b |\n|-|-|\n| 1 | 2 |\n\nend\n", 40, 10)
	if !m.openTableWidget() {
		t.Fatal("widget did not open")
	}
	m.recompute()
	x, y := cellOf(t, m, "end")
	m.Press(x, y, false)
	if m.Doc().Dirty() || m.hasBlockEdit() {
		t.Fatalf("dirty=%v widget=%v", m.Doc().Dirty(), m.hasBlockEdit())
	}
}

// Every cell of every row must be clickable without a panic.
func TestPress_AnyCell(t *testing.T) {
	src := "---\nt: 1\n---\n# H\n\n> [!warning] Mind\n> body\n\n1. a\n   - b\n\n| 日本 | b |\n|---|---|\n| 1 | long cell that wraps a lot |\n\n---\n\n    code\n\n"
	for _, zen := range []bool{false, true} {
		for _, w := range []int{1, 9, 40} {
			for y := 0; y < 30; y++ {
				for x := 0; x < w+3; x++ {
					m := pointerModel(src, w, 30)
					m.SetZen(zen)
					m.Press(x, y, false)
					m.Drag(w-1, 29-y)
					_ = m.View()
				}
			}
		}
	}
	empty := pointerModel("", 10, 3)
	empty.Press(4, 2, false)
	_ = empty.View()
}
