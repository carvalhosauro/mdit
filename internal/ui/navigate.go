package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/carvalhosauro/mdit/internal/doc"
)

// navKind says how a note is reached, which decides what the history records.
type navKind int

const (
	navOpen navKind = iota
	navBack
	navForward
)

// place is where the reader was in a note, restored when they return to it.
type place struct {
	cursor doc.Position
	scroll int
}

// baseMode is the mode to return to when an overlay or prompt closes.
func (a *App) baseMode() mode {
	if a.editor.Zen() {
		return modeZen
	}
	return modeEdit
}

// requestOpen opens path, prompting if the current doc is dirty.
func (a *App) requestOpen(path string) (tea.Model, tea.Cmd) {
	return a.requestNav(navOpen, path)
}

func (a *App) requestNav(kind navKind, path string) (tea.Model, tea.Cmd) {
	a.editor.CommitPending()
	if path == a.editor.Doc().Path() {
		a.mode = a.baseMode()
		return a, nil
	}
	if a.editor.Doc().Dirty() {
		a.enterPrompt(promptQuitDirty, func() tea.Msg { return openNoteMsg{path: path, kind: kind} })
		return a, nil
	}
	return a.navigate(kind, path)
}

// navigate loads path into the editor and records the move in the history.
func (a *App) navigate(kind navKind, path string) (tea.Model, tea.Cmd) {
	a.mode = a.baseMode()
	d, err := doc.Load(path)
	if err != nil {
		return a, a.flashErr(err.Error())
	}
	cur := a.editor.Doc().Path()
	switch kind {
	case navOpen:
		if cur != "" && cur != path {
			a.history = append(a.history, cur)
			a.forward = nil
		}
	case navBack:
		a.history = a.history[:len(a.history)-1]
		a.forward = append(a.forward, cur)
	case navForward:
		a.forward = a.forward[:len(a.forward)-1]
		a.history = append(a.history, cur)
	}
	a.places[cur] = place{cursor: a.editor.Cursor(), scroll: a.editor.Scroll()}

	a.editor.SetDoc(d)
	a.statusErr = ""
	a.statusMsg = ""
	a.prompt = promptNone
	a.afterPrompt = nil
	a.acActive = false
	a.layoutEditor()
	if p, ok := a.places[path]; ok {
		a.editor.SetCursor(p.cursor)
		a.editor.SetScroll(p.scroll)
	}
	a.revealCurrent()
	return a, nil
}

func (a *App) goBack() (tea.Model, tea.Cmd) {
	if len(a.history) == 0 {
		return a, a.flashOK("no previous note")
	}
	return a.requestNav(navBack, a.history[len(a.history)-1])
}

func (a *App) goForward() (tea.Model, tea.Cmd) {
	if len(a.forward) == 0 {
		return a, a.flashOK("no next note")
	}
	return a.requestNav(navForward, a.forward[len(a.forward)-1])
}

func (a *App) prevFile() (tea.Model, tea.Cmd) { return a.stepFile(-1) }
func (a *App) nextFile() (tea.Model, tea.Cmd) { return a.stepFile(1) }

// stepFile opens the note before or after the current one in the file tree.
func (a *App) stepFile(delta int) (tea.Model, tea.Cmd) {
	a.revealCurrent()
	cur := a.editor.Doc().Path()
	at := -1
	for i, r := range a.side.rows {
		if !r.isDir && r.path == cur {
			at = i
		}
	}
	if at < 0 && delta < 0 {
		at = len(a.side.rows)
	}
	for i := at + delta; i >= 0 && i < len(a.side.rows); i += delta {
		if !a.side.rows[i].isDir {
			return a.requestOpen(a.side.rows[i].path)
		}
	}
	if delta < 0 {
		return a, a.flashOK("first file")
	}
	return a, a.flashOK("last file")
}
