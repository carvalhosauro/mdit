package ui

import (
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/carvalhosauro/mdit/internal/vault"
)

const (
	sidebarMinTerm = 60 // narrower terminals keep the whole width for the note
	sidebarMinW    = 22
	sidebarMaxW    = 36
	// Vaults up to this size start with every folder open.
	sidebarExpandLimit = 60
)

// treeRow is one visible row of the file tree: a folder or a note.
type treeRow struct {
	name  string
	path  string // absolute note path; for a folder, its vault-relative path
	depth int
	isDir bool
}

// sidebar is the file tree on the left of the editor.
type sidebar struct {
	on     bool
	open   map[string]bool // folder (vault-relative) → expanded
	rows   []treeRow
	sel    int
	scroll int
}

// treeDir is a folder while the tree is being built.
type treeDir struct {
	dirs  map[string]*treeDir
	notes []vault.Note
}

// ShowSidebar turns the file tree on when the vault has more than one note.
func (a *App) ShowSidebar() {
	if a.vault == nil || len(a.vault.List()) < 2 {
		return
	}
	a.side.on = true
	a.revealCurrent()
}

// sidebarWidth is the width of the tree, without its border; 0 when hidden.
func (a *App) sidebarWidth() int {
	if !a.side.on || a.editor.Zen() || a.width < sidebarMinTerm {
		return 0
	}
	return max(sidebarMinW, min(sidebarMaxW, a.width/4))
}

// editorX is the screen column where the editor starts.
func (a *App) editorX() int {
	if w := a.sidebarWidth(); w > 0 {
		return w + 1
	}
	return 0
}

// refreshSidebar rebuilds the visible rows from the vault index.
func (a *App) refreshSidebar() {
	a.side.rows = nil
	if a.vault == nil {
		return
	}
	notes := a.vault.List()
	root := &treeDir{}
	for _, n := range notes {
		dir := root
		for _, part := range a.folderParts(n.Path) {
			if dir.dirs == nil {
				dir.dirs = map[string]*treeDir{}
			}
			if dir.dirs[part] == nil {
				dir.dirs[part] = &treeDir{}
			}
			dir = dir.dirs[part]
		}
		dir.notes = append(dir.notes, n)
	}
	a.appendTree(root, "", 0, len(notes) <= sidebarExpandLimit)
	a.side.sel = max(0, min(a.side.sel, len(a.side.rows)-1))
}

// folderParts splits the vault-relative folder of path; nil at the root.
func (a *App) folderParts(path string) []string {
	rel, err := filepath.Rel(a.vault.Root(), filepath.Dir(path))
	if err != nil || rel == "." {
		return nil
	}
	return strings.Split(rel, string(filepath.Separator))
}

func (a *App) appendTree(d *treeDir, rel string, depth int, openByDefault bool) {
	names := make([]string, 0, len(d.dirs))
	for name := range d.dirs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(rel, name)
		if _, seen := a.side.open[path]; !seen {
			a.side.open[path] = openByDefault
		}
		a.side.rows = append(a.side.rows, treeRow{name: name, path: path, depth: depth, isDir: true})
		if a.side.open[path] {
			a.appendTree(d.dirs[name], path, depth+1, openByDefault)
		}
	}
	for _, n := range d.notes {
		a.side.rows = append(a.side.rows, treeRow{name: n.Name, path: n.Path, depth: depth})
	}
}

// revealCurrent opens the folders above the current note and selects it.
func (a *App) revealCurrent() {
	cur := a.editor.Doc().Path()
	if a.vault == nil || cur == "" {
		return
	}
	rel := ""
	for _, part := range a.folderParts(cur) {
		rel = filepath.Join(rel, part)
		a.side.open[rel] = true
	}
	a.refreshSidebar()
	for i, r := range a.side.rows {
		if r.path == cur {
			a.selectRow(i)
		}
	}
}

// sidebarRows is how many tree rows fit under the title.
func (a *App) sidebarRows() int { return max(1, a.height-2) }

func (a *App) selectRow(i int) {
	a.side.sel = max(0, min(i, len(a.side.rows)-1))
	h := a.sidebarRows()
	if a.side.sel < a.side.scroll {
		a.side.scroll = a.side.sel
	}
	if a.side.sel >= a.side.scroll+h {
		a.side.scroll = a.side.sel - h + 1
	}
	a.scrollSidebar(0)
}

func (a *App) scrollSidebar(delta int) {
	last := max(0, len(a.side.rows)-a.sidebarRows())
	a.side.scroll = max(0, min(a.side.scroll+delta, last))
}

// cmdSidebar shows the tree if needed and gives it the keyboard; ^T there hides
// it (handleSidebarKey).
func (a *App) cmdSidebar() (tea.Model, tea.Cmd) {
	if a.width < sidebarMinTerm {
		return a, a.flashErr("terminal too narrow for the file tree; use ^P")
	}
	a.editor.CommitPending()
	if a.vault != nil {
		_ = a.vault.Rescan()
		a.refreshFinderItems()
	}
	a.side.on = true
	a.mode = modeSidebar
	a.layoutEditor()
	a.revealCurrent()
	return a, nil
}

func (a *App) handleSidebarKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlT:
		a.side.on = false
		a.mode = modeEdit
		a.layoutEditor()
		return a, nil
	case tea.KeyEscape, tea.KeyTab:
		a.mode = modeEdit
		return a, nil
	case tea.KeyUp:
		a.selectRow(a.side.sel - 1)
	case tea.KeyDown:
		a.selectRow(a.side.sel + 1)
	case tea.KeyPgUp:
		a.selectRow(a.side.sel - a.sidebarRows())
	case tea.KeyPgDown:
		a.selectRow(a.side.sel + a.sidebarRows())
	case tea.KeyHome:
		a.selectRow(0)
	case tea.KeyEnd:
		a.selectRow(len(a.side.rows) - 1)
	case tea.KeyLeft, tea.KeyRight:
		a.foldSelected(msg.Type == tea.KeyRight)
	case tea.KeyEnter:
		return a.activateRow(a.side.sel)
	default:
		// App-level keys (^P, ^S, ^Q…) work here too; typing does nothing.
		if b := findBinding(msg); b != nil {
			a.mode = modeEdit
			return b.run(a)
		}
	}
	return a, nil
}

// foldSelected opens or closes the selected folder. Closing on a note or on a
// closed folder moves up to its parent.
func (a *App) foldSelected(open bool) {
	if len(a.side.rows) == 0 {
		return
	}
	r := a.side.rows[a.side.sel]
	if r.isDir && a.side.open[r.path] != open {
		a.side.open[r.path] = open
		a.refreshSidebar()
		a.scrollSidebar(0)
		return
	}
	if open {
		return
	}
	for i := a.side.sel - 1; i >= 0; i-- {
		if a.side.rows[i].depth < r.depth {
			a.selectRow(i)
			return
		}
	}
}

// activateRow opens a note or toggles a folder.
func (a *App) activateRow(i int) (tea.Model, tea.Cmd) {
	if i < 0 || i >= len(a.side.rows) {
		return a, nil
	}
	a.side.sel = i
	r := a.side.rows[i]
	if r.isDir {
		a.foldSelected(!a.side.open[r.path])
		return a, nil
	}
	a.mode = modeEdit
	return a.requestOpen(r.path)
}

// viewSidebar renders the tree as exactly h lines, border included.
func (a *App) viewSidebar(h int) []string {
	th, w := a.theme, a.sidebarWidth()
	focused := a.mode == modeSidebar
	border := th.MenuBorder.Render("│")
	if focused {
		border = th.MenuSelected.Render("│")
	}
	cur := a.editor.Doc().Path()

	lines := make([]string, h)
	for y := range lines {
		text, style := "", th.Menu
		i := a.side.scroll + y - 1
		switch {
		case y == 0:
			text, style = " "+filepath.Base(a.vault.Root()), th.MenuTitle
		case i < len(a.side.rows):
			r := a.side.rows[i]
			marker := "  "
			if r.isDir {
				style, marker = th.Dim, "▸ "
				if a.side.open[r.path] {
					marker = "▾ "
				}
			} else if r.path == cur {
				style, marker = th.MenuSelected, "● "
			}
			if focused && i == a.side.sel {
				style = th.Selection
			}
			text = " " + strings.Repeat("  ", r.depth) + marker + r.name
		}
		if runewidth.StringWidth(text) > w {
			text = truncateCells(text, w-1) + "…"
		}
		lines[y] = style.Render(runewidth.FillRight(text, w)) + border
	}
	return lines
}

// viewMain draws the file tree and the editor side by side over bottom.
func (a *App) viewMain(bottom string) string {
	ed := a.editor.View()
	if ed == "" {
		return bottom
	}
	if a.sidebarWidth() == 0 {
		return ed + "\n" + bottom
	}
	lines := strings.Split(ed, "\n")
	for i, side := range a.viewSidebar(len(lines)) {
		lines[i] = side + lines[i]
	}
	return strings.Join(lines, "\n") + "\n" + bottom
}
