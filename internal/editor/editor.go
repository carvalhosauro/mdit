// Package editor implements the mdit inline-render editor widget: a bubbletea
// component that shows a markdown document with every block rendered in place,
// except the block under the cursor, which is shown as raw source so it can be
// edited. The layout is virtualized (only the visible screen slice is drawn) and
// rendered blocks are cached by content, so a keystroke re-renders at most the
// one block it touched.
package editor

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/carvalhosauro/mdit/internal/blockedit"
	"github.com/carvalhosauro/mdit/internal/doc"
	"github.com/carvalhosauro/mdit/internal/mdparse"
	"github.com/carvalhosauro/mdit/internal/render"
	"github.com/carvalhosauro/mdit/internal/theme"
)

// FollowLinkMsg is emitted (via a tea.Cmd) when the user presses Ctrl+O (or
// Ctrl+]) on a [[wikilink]] or [label](dest) under the cursor. The App resolves
// vault targets and shows external URLs on the status bar.
type FollowLinkMsg struct{ Target string }

// AutocompleteMsg is emitted (via a tea.Cmd) right after the user types the
// second '[' of a "[[" so the UI can open the note-completion popup.
type AutocompleteMsg struct{ Query string }

// Model is the editor widget. The zero value is not usable; construct one with
// New.
type Model struct {
	doc      *doc.Document
	theme    theme.Theme
	isBroken func(string) bool

	width, height int

	cursor  doc.Position
	goalCol int              // remembered target column for vertical (up/down) motion
	scroll  int              // top screen row of the viewport
	zen     bool             // when true, all blocks are rendered (no raw cursor block)
	editing bool             // lazy-raw: structural cursor block shown raw only while true
	active  blockedit.Widget // structured block editor (S1: table); nil = none

	// Captured when opening a widget so Commit/Cancel can restore range/cursor.
	widgetBlockStart int
	widgetBlockEnd   int
	cursorBeforeOpen doc.Position

	// Selection is editor state (not doc): selOn+selAnchor with cursor as the
	// other end. register is the internal yank/paste buffer (S0).
	selOn     bool
	selAnchor doc.Position
	register  string

	// Mouse state: a held press, where it began, and the clicked caret cell.
	dragging   bool
	dragAnchor doc.Position
	caret      clickCaret

	// layout state, rebuilt by recompute.
	result        mdparse.Result
	blocks        []mdparse.Block
	layouts       []blockLayout
	prefix        []int
	cursorBlock   int
	layoutVersion int // doc.Version() the current parse reflects
	layoutWidth   int // width the current parse/layout reflects

	cache map[cacheKey][]string

	// renderBlock renders a non-cursor block; a field so tests can wrap it to
	// count render calls. Defaults to render.Block.
	renderBlock func(res mdparse.Result, i int, ctx render.Context) []string

	// placeholder is dim hint text drawn on the first row when the buffer is a
	// single empty line; empty string disables it.
	placeholder string
}

// New constructs an editor Model over d with the given theme and broken-link
// predicate (isBroken may be nil). Call SetSize before View.
func New(d *doc.Document, th theme.Theme, isBroken func(string) bool) Model {
	m := Model{
		doc:           d,
		theme:         th,
		isBroken:      isBroken,
		cache:         make(map[cacheKey][]string),
		renderBlock:   render.Block,
		layoutVersion: -1,
	}
	m.recompute()
	return m
}

// SetSize sets the viewport dimensions and rebuilds the layout.
func (m *Model) SetSize(w, h int) {
	m.width, m.height = w, h
	m.recompute()
}

// Cursor returns the current cursor position (Col in runes).
func (m Model) Cursor() doc.Position { return m.cursor }

// Doc returns the underlying document.
func (m Model) Doc() *doc.Document { return m.doc }

// SetDoc swaps the document and resets cursor, scroll, selection, and layout.
func (m *Model) SetDoc(d *doc.Document) {
	m.doc = d
	m.cursor = doc.Position{}
	m.goalCol = 0
	m.scroll = 0
	m.clearSelection()
	m.dragging = false
	m.caret = clickCaret{}
	m.editing = false
	m.active = nil
	m.blocks = nil
	m.layouts = nil
	m.prefix = nil
	m.cache = make(map[cacheKey][]string)
	m.layoutVersion = -1
	m.recompute()
}

// SetCursor moves the cursor to p (clamped on next recompute) and rebuilds layout.
func (m *Model) SetCursor(p doc.Position) {
	m.cursor = p
	m.goalCol = p.Col
	m.recompute()
}

// InsertText inserts s at the cursor (replacing any selection) and rebuilds layout.
func (m *Model) InsertText(s string) {
	m.deleteSelection()
	m.cursor = m.doc.Insert(m.cursor, s)
	m.goalCol = m.cursor.Col
	m.recompute()
}

// SetPlaceholder sets the dim hint drawn when the document is a single empty
// line. It does not force a re-layout; View reads it directly.
func (m *Model) SetPlaceholder(s string) { m.placeholder = s }

// SetZen toggles read-only fully-rendered mode (no raw cursor block).
func (m *Model) SetZen(on bool) {
	m.zen = on
	if on {
		m.active = nil
		m.editing = false
	}
	m.recompute()
}

// hasBlockEdit reports whether a structured block widget is active.
func (m Model) hasBlockEdit() bool { return m.active != nil }

// BlockEditHint returns a short English status hint when a widget is active.
func (m Model) BlockEditHint() string {
	if m.active == nil {
		return ""
	}
	return "table │ tab cell · ^⇧↓ row · esc cancel"
}

// Zen reports whether the editor is in zen (fully rendered) mode.
func (m Model) Zen() bool { return m.zen }

// Scroll returns the top screen row of the viewport.
func (m Model) Scroll() int { return m.scroll }

// CursorViewportRowCol returns the cursor's position relative to the visible
// viewport: row in [0, height) and cell column. The UI layer uses it to anchor
// popups (e.g. wikilink autocomplete) next to the cursor.
func (m Model) CursorViewportRowCol() (row, col int) {
	r, c := m.cursorScreenRowCol()
	return r - m.scroll, c
}

// SetScroll sets the viewport scroll offset (clamped).
func (m *Model) SetScroll(s int) {
	m.scroll = s
	m.clampScroll()
}

// Update handles incoming messages (currently key and window-size messages) and
// returns the updated model plus any command to run.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// View renders exactly height screen lines joined by "\n", drawing the cursor by
// inverting the cell it occupies (raw block) or a focus caret on the mapped row
// of a lazy-rendered structural block.
func (m Model) View() string {
	if m.height < 1 {
		return ""
	}
	curRow, _ := m.cursorScreenRowCol()

	var b strings.Builder
	for i := 0; i < m.height; i++ {
		sr := m.scroll + i
		if i > 0 {
			b.WriteByte('\n')
		}
		if !m.zen && sr == curRow {
			if m.active != nil {
				// Widget paints its own focus; don't overlay the doc caret.
				b.WriteString(m.screenLine(sr))
			} else if m.cursorBlockRaw() {
				b.WriteString(m.renderCursorRow())
			} else {
				// Lazy-raw structural: keep content readable but show a caret so
				// the user can see which row they're on.
				b.WriteString(m.renderLazyFocusRow(sr))
			}
			continue
		}
		if row, ok := m.selectedRow(sr); ok {
			b.WriteString(row)
			continue
		}
		b.WriteString(m.screenLine(sr))
	}
	return b.String()
}

// renderCursorRow rebuilds the cursor's screen row from raw text, styling the
// cell under the cursor with a reversed RawBlock style and painting any active
// selection with theme.Selection. The cursor block is always raw, so cells are
// plain (single-style) segments and inversion is exact without ANSI surgery.
func (m Model) renderCursorRow() string {
	// P3: an empty buffer shows a dim placeholder after the cursor, so a fresh
	// note isn't a blank void. It vanishes on the first character typed.
	if m.placeholder != "" && m.doc.LineCount() == 1 && m.doc.Line(0) == "" {
		rev := m.theme.RawBlock.Reverse(true)
		return rev.Render(" ") + m.theme.Dim.Render(m.placeholder)
	}
	_, wr, idx, _ := m.cursorLocation()
	style := m.theme.RawBlock
	rev := style.Reverse(true)
	selStyle := m.theme.Selection

	runes := []rune(wr.text)
	selFrom, selTo, hasSel := m.Selection()
	line := m.cursor.Line

	var b strings.Builder
	for i := 0; i <= len(runes); i++ {
		pos := doc.Position{Line: line, Col: wr.startCol + i}
		inSel := hasSel && posInRange(pos, selFrom, selTo)
		if i == len(runes) {
			if i == idx {
				b.WriteString(rev.Render(" "))
			}
			break
		}
		cell := string(runes[i])
		switch {
		case i == idx:
			b.WriteString(rev.Render(cell))
		case inSel:
			b.WriteString(selStyle.Render(cell))
		default:
			b.WriteString(style.Render(cell))
		}
	}
	return b.String()
}

// renderLazyFocusRow paints a visible caret on a rendered (non-raw) structural
// block under the cursor. The row is restyled from stripped text so the caret
// position is exact; the rest of the row keeps a subtle RawBlock background so
// the focused line stands out while the table/code content stays readable.
func (m Model) renderLazyFocusRow(sr int) string {
	plain := ansi.Strip(m.screenLine(sr))
	runes := []rune(plain)
	_, _, _, cellCol := m.cursorLocation()
	col := cellCol
	if col < 0 {
		col = 0
	}
	if col > len(runes) {
		col = len(runes)
	}

	style := m.theme.RawBlock
	rev := style.Reverse(true)

	if len(runes) == 0 {
		return rev.Render(" ")
	}

	var b strings.Builder
	for i := 0; i <= len(runes); i++ {
		if i == len(runes) {
			if i == col {
				b.WriteString(rev.Render(" "))
			}
			break
		}
		cell := string(runes[i])
		if i == col {
			b.WriteString(rev.Render(cell))
		} else {
			b.WriteString(style.Render(cell))
		}
	}
	return b.String()
}
