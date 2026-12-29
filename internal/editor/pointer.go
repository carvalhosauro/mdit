package editor

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/carvalhosauro/mdit/internal/blockedit"
	"github.com/carvalhosauro/mdit/internal/doc"
	"github.com/carvalhosauro/mdit/internal/mdparse"
)

// Mouse support. A raw block maps cells to source columns exactly. A rendered
// block has no such map (markers are hidden, text is re-wrapped), so a click is
// located by word: the nth occurrence of a word on screen is the nth occurrence
// of that word in the visible source of the block.

// clickCaret pins the caret of a rendered structural block to the clicked cell;
// the cursor alone can only estimate it. It holds while pos, version and width
// are still the ones of the click.
type clickCaret struct {
	pos            doc.Position
	version, width int
	row, cell      int // relative to the block
}

// word is a run of letters and digits at row/col: a screen row and cell, or a
// source line and rune column.
type word struct {
	text     string
	row      int
	col, end int // half-open
}

var (
	bareURLRe     = regexp.MustCompile(`https?://[^\s<>()|]+`)
	linkDestRe    = regexp.MustCompile(`\]\([^)]*\)`)
	wikiTargetRe  = regexp.MustCompile(`\[\[[^\[\]|]+\|`)
	taskCheckerRe = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\[[ xX]\]`)
)

// ScrollBy moves the viewport by rows without moving the cursor.
func (m *Model) ScrollBy(rows int) { m.SetScroll(m.scroll + rows) }

// Press handles a left click at viewport cell (x, y). A click on a rendered link
// returns its target and leaves the cursor alone; followRaw extends that to links
// in the raw block. Any other click moves the cursor there and arms a drag.
func (m *Model) Press(x, y int, followRaw bool) (target string) {
	m.dragging = false
	if len(m.blocks) == 0 {
		return ""
	}
	m.settleWidget()
	sr := m.scroll + y
	pos, link := m.locate(sr, x)
	if link != "" && (followRaw || !m.rowIsRaw(sr)) {
		return link
	}
	if m.zen {
		return ""
	}
	m.clearSelection()
	m.placeCursor(pos, sr, x)
	m.dragging = true
	m.dragAnchor = m.cursor
	return ""
}

// Drag extends the selection from the last Press to viewport cell (x, y),
// scrolling when the pointer is at the top or bottom edge.
func (m *Model) Drag(x, y int) {
	if !m.dragging {
		return
	}
	switch {
	case y <= 0:
		y = 0
		m.ScrollBy(-1)
	case y >= m.height-1:
		y = m.height - 1
		m.ScrollBy(1)
	}
	sr := m.scroll + y
	pos, _ := m.locate(sr, x)
	m.selOn = true
	m.selAnchor = m.dragAnchor
	m.placeCursor(pos, sr, x)
}

// Release ends a drag, dropping an empty selection.
func (m *Model) Release() {
	m.dragging = false
	if !m.HasSelection() {
		m.clearSelection()
	}
}

// Dragging reports whether a press is being held.
func (m Model) Dragging() bool { return m.dragging }

// CommitPending writes an open table widget to the document, so leaving the
// note cannot lose cells that were typed but not committed.
func (m *Model) CommitPending() { m.settleWidget() }

// settleWidget closes an open widget. An untouched one is cancelled, because a
// commit reformats the table and would mark the note as changed.
func (m *Model) settleWidget() {
	if m.active == nil {
		return
	}
	sig := blockedit.Commit
	raw := m.rawRange(m.widgetBlockStart, m.widgetBlockEnd)
	if fresh, ok := openTableFn(raw, m.cursorBeforeOpen, m.widgetBlockStart); ok &&
		slices.Equal(fresh.CommitLines(), m.active.CommitLines()) {
		sig = blockedit.Cancel
	}
	m.finishBlockEdit(sig)
}

// placeCursor moves the cursor to pos and keeps the clicked row under the
// pointer, although blocks change height as they turn raw or rendered.
func (m *Model) placeCursor(pos doc.Position, sr, cell int) {
	y := sr - m.scroll
	bi, row := m.blockAtRow(sr)
	top := m.prefix[bi] - m.scroll
	m.cursor = pos
	m.goalCol = pos.Col
	m.recompute()
	if m.cursorBlockRaw() {
		cur, _ := m.cursorScreenRowCol()
		m.SetScroll(cur - y)
		return
	}
	m.caret = clickCaret{pos: m.cursor, version: m.doc.Version(), width: m.effWidth(), row: row, cell: cell}
	m.SetScroll(m.prefix[bi] - top)
}

// pinnedCaret returns the clicked row and cell while they still apply.
func (m Model) pinnedCaret() (row, cell int, ok bool) {
	c := m.caret
	if c.width == 0 || c.pos != m.cursor || c.version != m.doc.Version() || c.width != m.effWidth() ||
		c.row >= m.layouts[m.cursorBlock].height {
		return 0, 0, false
	}
	return c.row, c.cell, true
}

// blockAtRow returns the block drawn at absolute screen row sr and the row
// inside it, clamping rows outside the document to its first or last row.
func (m Model) blockAtRow(sr int) (bi, row int) {
	total := m.prefix[len(m.prefix)-1]
	sr = max(0, min(sr, total-1))
	for bi < len(m.blocks)-1 && m.prefix[bi+1] <= sr {
		bi++
	}
	return bi, sr - m.prefix[bi]
}

func (m Model) rowIsRaw(sr int) bool {
	bi, _ := m.blockAtRow(sr)
	return m.layouts[bi].raw
}

// locate maps an absolute screen row and cell to a source position, and to the
// target of the link drawn there, if any.
func (m Model) locate(sr, cell int) (doc.Position, string) {
	total := m.prefix[len(m.prefix)-1]
	if sr >= total {
		last := m.doc.LineCount() - 1
		return doc.Position{Line: last, Col: runeLen(m.doc.Line(last))}, ""
	}
	bi, row := m.blockAtRow(sr)
	if m.layouts[bi].raw {
		line, wr := m.rawRowAt(bi, row)
		pos := doc.Position{Line: line, Col: wr.startCol + runeAtCell(wr.text, cell)}
		if cell >= runewidth.StringWidth(wr.text) {
			return pos, ""
		}
		return pos, linkAt(m.doc.Line(line), pos.Col)
	}
	return m.locateRendered(bi, row, cell)
}

// rawRowAt returns the source line and wrapped row drawn at row of raw block bi.
func (m Model) rawRowAt(bi, row int) (line int, wr wrapRow) {
	b := m.blocks[bi]
	for line = b.Start; line <= b.End; line++ {
		rows := wrapRaw(m.doc.Line(line), m.effWidth())
		if row < len(rows) {
			return line, rows[row]
		}
		row -= len(rows)
	}
	return b.End, wrapRow{}
}

func (m Model) locateRendered(bi, row, cell int) (doc.Position, string) {
	fallback := doc.Position{Line: m.renderedRowLine(bi, row)}
	screen := screenWords(m.layouts[bi].lines)

	// The clicked word, or else the nearest one on the row: left, then right.
	hit, next := -1, -1
	for i, w := range screen {
		if w.row != row {
			continue
		}
		if w.col <= cell {
			hit = i
		} else if next < 0 {
			next = i
		}
	}
	nearest := hit
	if nearest < 0 {
		nearest = next
	}
	if nearest < 0 {
		return fallback, ""
	}

	source := m.sourceWords(bi)
	w := screen[nearest]
	src, ok := matchWord(screen, nearest, source)
	if !ok {
		return fallback, ""
	}
	pos := doc.Position{Line: src.row, Col: src.col}
	switch {
	case cell >= w.end:
		// Past the word: step over the punctuation or space that follows it.
		line := []rune(m.doc.Line(src.row))
		pos.Col = src.end
		for i := w.end; i < cell && pos.Col < len(line) && !isWordRune(line[pos.Col]); i++ {
			pos.Col++
		}
	case cell > w.col:
		pos.Col = src.col + runeAtCell(w.text, cell-w.col)
	}

	if k := m.blocks[bi].Kind; hit < 0 || k == mdparse.CodeFence || k == mdparse.IndentedCode {
		return pos, ""
	}
	target := linkAt(m.doc.Line(src.row), src.col)
	if target == "" || cell < w.end {
		return pos, target
	}
	// Between two words: only a link when both belong to the same one.
	if next >= 0 {
		if after, ok := matchWord(screen, next, source); ok && after.row == src.row &&
			linkAt(m.doc.Line(after.row), after.col) == target {
			return pos, target
		}
	}
	return pos, ""
}

// renderedRowLine estimates the source line behind a row of a rendered block.
func (m Model) renderedRowLine(bi, row int) int {
	b := m.blocks[bi]
	span := b.End - b.Start + 1
	return b.Start + min(span-1, row*span/max(1, m.layouts[bi].height))
}

// matchWord finds the source word shown as screen[i]: same text, same ordinal.
func matchWord(screen []word, i int, source []word) (word, bool) {
	nth := 0
	for _, w := range screen[:i] {
		if strings.EqualFold(w.text, screen[i].text) {
			nth++
		}
	}
	var found word
	ok := false
	for _, w := range source {
		if !strings.EqualFold(w.text, screen[i].text) {
			continue
		}
		found, ok = w, true
		if nth == 0 {
			break
		}
		nth--
	}
	return found, ok
}

func screenWords(lines []string) []word {
	var out []word
	for row, ln := range lines {
		plain := []rune(ansi.Strip(ln))
		cells := make([]int, len(plain)+1)
		for i, r := range plain {
			cells[i+1] = cells[i] + runewidth.RuneWidth(r)
		}
		for _, w := range splitWords(plain, row) {
			w.col, w.end = cells[w.col], cells[w.end]
			out = append(out, w)
		}
	}
	return out
}

// sourceWords returns the words of block bi that its render shows, blanking the
// syntax that it hides.
func (m Model) sourceWords(bi int) []word {
	b := m.blocks[bi]
	start := b.Start
	code := b.Kind == mdparse.CodeFence || b.Kind == mdparse.IndentedCode
	if b.Kind == mdparse.CodeFence {
		start++ // the info string is not drawn
	}
	var out []word
	for ln := start; ln <= b.End; ln++ {
		line := m.doc.Line(ln)
		if !code {
			for _, re := range []*regexp.Regexp{linkDestRe, wikiTargetRe} {
				line = re.ReplaceAllStringFunc(line, blank)
			}
			if loc := taskCheckerRe.FindStringIndex(line); loc != nil {
				line = line[:loc[1]-3] + "   " + line[loc[1]:]
			}
		}
		out = append(out, splitWords([]rune(line), ln)...)
	}
	return out
}

// blank keeps the rune count, so columns after it stay true.
func blank(s string) string { return strings.Repeat(" ", utf8.RuneCountInString(s)) }

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

func splitWords(line []rune, row int) []word {
	var out []word
	for i := 0; i < len(line); i++ {
		if !isWordRune(line[i]) {
			continue
		}
		start := i
		for i < len(line) && isWordRune(line[i]) {
			i++
		}
		out = append(out, word{text: string(line[start:i]), row: row, col: start, end: i})
	}
	return out
}

// runeAtCell returns the index of the rune covering cell, or the rune count when
// cell is past the end.
func runeAtCell(s string, cell int) int {
	i, w := 0, 0
	for _, r := range s {
		w += runewidth.RuneWidth(r)
		if cell < w {
			return i
		}
		i++
	}
	return i
}

// linkAt returns the target of the wikilink, markdown link or bare URL at rune
// column col, or "".
func linkAt(line string, col int) string {
	if t, ok := mdparse.WikiLinkAt(line, col); ok {
		return t
	}
	if t, ok := mdparse.LinkAt(line, col); ok {
		return t
	}
	for _, loc := range bareURLRe.FindAllStringIndex(line, -1) {
		url := strings.TrimRight(line[loc[0]:loc[1]], ".,;:!?\"'*_`")
		start := utf8.RuneCountInString(line[:loc[0]])
		if col >= start && col < start+utf8.RuneCountInString(url) {
			return url
		}
	}
	return ""
}

// selectedRow repaints screen row sr when the selection touches it: cell by cell
// in the raw block, whole rows in rendered ones.
func (m Model) selectedRow(sr int) (string, bool) {
	from, to, ok := m.Selection()
	if !ok || m.zen || sr >= m.prefix[len(m.prefix)-1] {
		return "", false
	}
	bi, row := m.blockAtRow(sr)
	if b := m.blocks[bi]; b.End < from.Line || b.Start > to.Line {
		return "", false
	}
	if !m.layouts[bi].raw {
		line := m.renderedRowLine(bi, row)
		if line < from.Line || line > to.Line || (line == to.Line && to.Col == 0) {
			return "", false
		}
		plain := ansi.Strip(m.screenLine(sr))
		if plain == "" {
			plain = " "
		}
		return m.theme.Selection.Render(plain), true
	}
	line, wr := m.rawRowAt(bi, row)
	runes := []rune(wr.text)
	lo, hi := 0, len(runes)
	if line < from.Line || line > to.Line {
		return "", false
	}
	if line == from.Line {
		lo = max(0, min(from.Col-wr.startCol, len(runes)))
	}
	if line == to.Line {
		hi = max(lo, min(to.Col-wr.startCol, len(runes)))
	}
	style := m.theme.RawBlock
	return style.Render(string(runes[:lo])) + m.theme.Selection.Render(string(runes[lo:hi])) +
		style.Render(string(runes[hi:])), true
}
