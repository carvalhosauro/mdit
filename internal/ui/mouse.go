package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const wheelRows = 3

// finderHeaderRows is the title or filter line of the list plus the blank below.
const finderHeaderRows = 2

// handleMouse routes a mouse event to whatever is drawn under the pointer.
func (a *App) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	press := msg.Action == tea.MouseActionPress
	click := press && msg.Button == tea.MouseButtonLeft
	wheel := wheelDelta(msg)

	switch a.mode {
	case modeHelp:
		if click {
			a.mode = a.baseMode()
		}
		return a, nil
	case modePrompt:
		if click && msg.Y == a.height-1 {
			return a.clickPrompt(msg.X)
		}
		return a, nil
	case modeFinder:
		return a.finderMouse(msg, click, wheel)
	case modeAutocomplete:
		if wheel != 0 {
			a.acIndex = max(0, min(a.acIndex+wheel, len(a.acItems)-1))
			return a, nil
		}
		if !click {
			return a, nil
		}
		if i, ok := a.acItemAt(msg.X, msg.Y); ok {
			a.acIndex = i
			return a.acceptAutocomplete()
		}
		a.mode = modeEdit
		a.acActive = false
	}

	switch {
	case press && msg.Button == tea.MouseButtonBackward:
		return a.goBack()
	case press && msg.Button == tea.MouseButtonForward:
		return a.goForward()
	case msg.Action == tea.MouseActionRelease:
		a.editor.Release()
		return a, nil
	case msg.Action == tea.MouseActionMotion:
		a.editor.Drag(max(0, msg.X-a.editorX()), msg.Y)
		return a, nil
	}

	if msg.X < a.editorX() {
		if wheel != 0 {
			a.scrollSidebar(wheel * wheelRows)
		} else if click && msg.Y >= 1 && msg.Y < a.height-1 {
			return a.activateRow(a.side.scroll + msg.Y - 1)
		}
		return a, nil
	}
	if wheel != 0 {
		a.editor.ScrollBy(wheel * wheelRows)
		return a, nil
	}
	if !click || msg.Y >= a.height-1 {
		return a, nil
	}
	a.mode = a.baseMode()
	if target := a.editor.Press(msg.X-a.editorX(), msg.Y, msg.Alt || msg.Ctrl); target != "" {
		return a.handleFollowLink(target)
	}
	return a, nil
}

// wheelDelta is -1 for wheel up, 1 for wheel down, 0 for anything else.
func wheelDelta(msg tea.MouseMsg) int {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return -1
	case tea.MouseButtonWheelDown:
		return 1
	}
	return 0
}

// clickPrompt answers a prompt from a click on one of its " / " options.
func (a *App) clickPrompt(x int) (tea.Model, tea.Cmd) {
	at := 0
	for _, option := range strings.SplitAfter(a.promptText(), " / ") {
		at += runewidth.StringWidth(option)
		if x >= at {
			continue
		}
		i, j := strings.LastIndex(option, "["), strings.LastIndex(option, "]")
		if i < 0 || j < i {
			return a, nil
		}
		key := option[i+1 : j]
		if key == "Esc" {
			return a.handlePromptKey(tea.KeyMsg{Type: tea.KeyEscape})
		}
		return a.handlePromptKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	}
	return a, nil
}

func (a *App) finderMouse(msg tea.MouseMsg, click bool, wheel int) (tea.Model, tea.Cmd) {
	if wheel != 0 {
		a.moveFinder(wheel)
		return a, nil
	}
	if !click {
		return a, nil
	}
	box := a.finderBox()
	x, y := centerOrigin(box, a.width, a.height)
	if msg.X < x || msg.X >= x+lipgloss.Width(box) || msg.Y < y || msg.Y >= y+lipgloss.Height(box) {
		a.closeFinder()
		return a, nil
	}
	row := msg.Y - y - 1 - finderHeaderRows
	if row < 0 {
		return a, nil
	}
	row /= a.finderItemRows
	p := a.finder.Paginator
	if row >= p.ItemsOnPage(len(a.finder.VisibleItems())) {
		return a, nil
	}
	i := p.Page*p.PerPage + row
	a.applyFinderFilter()
	a.finder.Select(i)
	return a.openFinderSelection()
}

// applyFinderFilter ends typing in the filter, keeping its matches.
func (a *App) applyFinderFilter() {
	if a.finder.FilterState() == list.Filtering {
		a.finder.SetFilterText(a.finder.FilterValue())
	}
}

func (a *App) moveFinder(delta int) {
	a.applyFinderFilter()
	if delta < 0 {
		a.finder.CursorUp()
	} else {
		a.finder.CursorDown()
	}
}
