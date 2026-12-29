package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/carvalhosauro/mdit/internal/doc"
	"github.com/carvalhosauro/mdit/internal/theme"
	"github.com/carvalhosauro/mdit/internal/vault"
)

// navApp opens a.md in a vault of a.md, b.md and sub/c.md, tree visible.
func navApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"a.md":     "# A\n\nsee [the b note](b.md#part)\n" + strings.Repeat("\nfill\n", 40),
		"b.md":     "# B\n\n" + strings.Repeat("row\n\n", 40),
		"sub/c.md": "# C\n",
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	v, err := vault.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := doc.Load(filepath.Join(root, "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	a := NewApp(v, d, theme.DefaultDark())
	a.ShowSidebar()
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	return a
}

// send delivers msg and then whatever navigation it asks for.
func send(a *App, msg tea.Msg) {
	_, cmd := a.Update(msg)
	if cmd != nil && a.mode != modeFinder && a.statusMsg == "" && a.statusErr == "" && !a.zenBarVisible {
		if m, ok := cmd().(openNoteMsg); ok {
			a.Update(m)
		}
	}
}

func click(a *App, x, y int) {
	send(a, tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	send(a, tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
}

func clickText(t *testing.T, a *App, text string) {
	t.Helper()
	for y, ln := range strings.Split(ansi.Strip(a.View()), "\n") {
		if i := strings.Index(ln, text); i >= 0 {
			click(a, ansi.StringWidth(ln[:i]), y)
			return
		}
	}
	t.Fatalf("%q not on screen:\n%s", text, ansi.Strip(a.View()))
}

func wantNote(t *testing.T, a *App, name string) {
	t.Helper()
	if got := a.fileName(); got != name {
		t.Fatalf("open note %s, want %s", got, name)
	}
}

func alt(k tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: k, Alt: true} }

func TestSidebar_ClickOpensAndFolds(t *testing.T) {
	a := navApp(t)
	clickText(t, a, "  b")
	wantNote(t, a, "b.md")
	clickText(t, a, "sub")
	if strings.Contains(ansi.Strip(a.View()), "  c ") {
		t.Fatal("click should fold the folder")
	}
	clickText(t, a, "sub")
	clickText(t, a, "  c ")
	wantNote(t, a, "c.md")
}

func TestSidebar_Keyboard(t *testing.T) {
	a := navApp(t)
	send(a, tea.KeyMsg{Type: tea.KeyCtrlT})
	send(a, tea.KeyMsg{Type: tea.KeyDown})
	send(a, tea.KeyMsg{Type: tea.KeyEnter})
	wantNote(t, a, "b.md")
	if a.mode != modeEdit {
		t.Fatalf("mode %d after opening", a.mode)
	}
	send(a, tea.KeyMsg{Type: tea.KeyCtrlT})
	send(a, tea.KeyMsg{Type: tea.KeyCtrlT})
	if a.sidebarWidth() != 0 {
		t.Fatal("second ^T should hide the tree")
	}
}

func TestLinkClick_ThenBackRestoresThePlace(t *testing.T) {
	a := navApp(t)
	send(a, tea.KeyMsg{Type: tea.KeyDown})
	clickText(t, a, "the b note")
	wantNote(t, a, "b.md")
	send(a, tea.MouseMsg{X: 60, Y: 5, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	scroll := a.editor.Scroll()
	if scroll != wheelRows {
		t.Fatalf("wheel scrolled to %d", scroll)
	}
	send(a, alt(tea.KeyLeft))
	wantNote(t, a, "a.md")
	if a.editor.Cursor().Line != 1 {
		t.Errorf("cursor %+v was not restored", a.editor.Cursor())
	}
	send(a, alt(tea.KeyRight))
	wantNote(t, a, "b.md")
	if a.editor.Scroll() != scroll {
		t.Errorf("scroll %d, want %d", a.editor.Scroll(), scroll)
	}
}

func TestStepFile_FollowsTheTreeAndKeepsZen(t *testing.T) {
	a := navApp(t)
	a.enterZen()
	send(a, alt(tea.KeyDown))
	wantNote(t, a, "b.md")
	if a.mode != modeZen || !a.editor.Zen() {
		t.Fatal("zen was lost")
	}
	a.clearFlash()
	send(a, alt(tea.KeyUp))
	send(a, alt(tea.KeyUp))
	wantNote(t, a, "c.md")
	send(a, alt(tea.KeyUp))
	wantNote(t, a, "c.md")
}

func TestBack_AsksBeforeDroppingChanges(t *testing.T) {
	a := navApp(t)
	send(a, alt(tea.KeyDown))
	a.editor.InsertText("draft")
	send(a, alt(tea.KeyLeft))
	wantNote(t, a, "b.md")
	if a.mode != modePrompt {
		t.Fatal("back should ask about unsaved changes")
	}
	clickText(t, a, "iscard")
	wantNote(t, a, "a.md")
	if len(a.history) != 0 || len(a.forward) != 1 {
		t.Fatalf("history %v forward %v", a.history, a.forward)
	}
}

func TestFinder_Mouse(t *testing.T) {
	a := navApp(t)
	send(a, tea.KeyMsg{Type: tea.KeyCtrlP})
	box := a.finderBox()
	x, y := centerOrigin(box, a.width, a.height)
	for i, ln := range strings.Split(ansi.Strip(box), "\n") {
		if strings.Contains(ln, " b ") {
			click(a, x+4, y+i)
			break
		}
	}
	wantNote(t, a, "b.md")
	send(a, tea.KeyMsg{Type: tea.KeyCtrlP})
	click(a, 0, 0)
	if a.mode != modeEdit {
		t.Fatal("click outside should close the finder")
	}
}

func TestView_KeepsTheTerminalSize(t *testing.T) {
	a := navApp(t)
	for _, w := range []int{30, 59, 60, 100, 200} {
		a.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		lines := strings.Split(a.View(), "\n")
		if len(lines) != 20 {
			t.Fatalf("width %d: %d lines", w, len(lines))
		}
		for i, ln := range lines {
			if got := ansi.StringWidth(ln); got > w {
				t.Errorf("width %d line %d is %d wide", w, i, got)
			}
		}
	}
}
