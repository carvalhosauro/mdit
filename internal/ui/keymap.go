package ui

import tea "github.com/charmbracelet/bubbletea"

// keyBinding is one app-level binding. It is the single source of truth for the
// edit-mode dispatch (handleEditKey), the help overlay, and the status-bar
// hints, so those three can never drift apart (the drift that once left ^C
// dead).
//
// Bindings with a nil run are handled by the editor widget, not the App (e.g.
// follow-link, undo/redo, autocomplete); they appear in help but are forwarded
// to the editor by handleEditKey's fallthrough.
type keyBinding struct {
	types    []tea.KeyType // keys that trigger this binding (empty = typed, editor-handled)
	alt      bool          // the binding needs Alt held
	hint     string        // display label in help, e.g. "^S"
	desc     string        // help description
	barLabel string        // short label for the status bar; non-empty ⇒ shown there
	run      func(*App) (tea.Model, tea.Cmd)
}

// bindings is the ordered list of every user-facing binding. Order is the help
// overlay's row order.
var bindings = []keyBinding{
	{types: []tea.KeyType{tea.KeyCtrlS}, hint: "^S", desc: "save", barLabel: "save", run: (*App).doSave},
	{types: []tea.KeyType{tea.KeyCtrlP}, hint: "^P", desc: "find note", barLabel: "notes", run: (*App).cmdOpenFinder},
	{types: []tea.KeyType{tea.KeyCtrlT}, hint: "^T", desc: "file tree (again hides it)", barLabel: "files", run: (*App).cmdSidebar},
	{types: []tea.KeyType{tea.KeyUp}, alt: true, hint: "alt+↑", desc: "previous file", run: (*App).prevFile},
	{types: []tea.KeyType{tea.KeyDown}, alt: true, hint: "alt+↓", desc: "next file", run: (*App).nextFile},
	{types: []tea.KeyType{tea.KeyLeft}, alt: true, hint: "alt+←", desc: "back in history", run: (*App).goBack},
	{types: []tea.KeyType{tea.KeyRight}, alt: true, hint: "alt+→", desc: "forward in history", run: (*App).goForward},
	{hint: "mouse", desc: "wheel scrolls, click opens or moves, drag selects"},
	{types: []tea.KeyType{tea.KeyCtrlE}, hint: "^E", desc: "zen mode", barLabel: "zen", run: (*App).enterZen},
	{types: []tea.KeyType{tea.KeyCtrlB}, hint: "^B", desc: "back to previous note", run: (*App).goBack},
	{types: []tea.KeyType{tea.KeyCtrlO, tea.KeyCtrlCloseBracket}, hint: "^O", desc: "follow [[wikilink]] or [link] under cursor"},
	{hint: "shift+arrows", desc: "extend selection"},
	{types: []tea.KeyType{tea.KeyCtrlA}, hint: "^A", desc: "select all"},
	{types: []tea.KeyType{tea.KeyCtrlW}, hint: "^W", desc: "copy selection"},
	{types: []tea.KeyType{tea.KeyCtrlX}, hint: "^X", desc: "cut selection"},
	{types: []tea.KeyType{tea.KeyCtrlV}, hint: "^V", desc: "paste"},
	{hint: "Enter / Esc", desc: "edit / leave table & code block"},
	{hint: "[[", desc: "wikilink autocomplete"},
	{hint: "^Z / ^Y", desc: "undo / redo"},
	{types: []tea.KeyType{tea.KeyCtrlG}, hint: "^G", desc: "this help", barLabel: "help", run: (*App).cmdHelp},
	{types: []tea.KeyType{tea.KeyCtrlC, tea.KeyCtrlQ}, hint: "^C / ^Q", desc: "quit", run: (*App).doQuit},
}

// findBinding returns the App-level binding for msg, or nil.
func findBinding(msg tea.KeyMsg) *keyBinding {
	for i, b := range bindings {
		if b.run == nil || (b.alt && !msg.Alt) {
			continue
		}
		for _, t := range b.types {
			if msg.Type == t {
				return &bindings[i]
			}
		}
	}
	return nil
}

// barHints builds the status-bar hint string from the bindings that opt into it
// (barLabel set), so the bar can't advertise a key the dispatch doesn't honor.
func barHints() string {
	s := ""
	for _, b := range bindings {
		if b.barLabel == "" {
			continue
		}
		if s != "" {
			s += "  "
		}
		s += b.hint + " " + b.barLabel
	}
	return s
}

// cmdOpenFinder / cmdHelp adapt the mode-setting helpers to the run signature.
func (a *App) cmdOpenFinder() (tea.Model, tea.Cmd) {
	a.openFinder()
	return a, nil
}

func (a *App) cmdHelp() (tea.Model, tea.Cmd) {
	a.mode = modeHelp
	return a, nil
}

// clearFlash removes any transient status message/error and invalidates pending
// expiry timers so a later tick can't clear a newer flash.
func (a *App) clearFlash() {
	a.statusErr = ""
	a.statusMsg = ""
	a.flashID++
}
