package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/tuikit/grid"
	"github.com/theduman/mongodiode/internal/tuikit/picker"
)

const doubleClickWindow = 400 * time.Millisecond

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	mm := msg.Mouse()
	switch msg.(type) {
	case tea.MouseClickMsg:
		m.forgetQuit()
		return m.click(mm)
	case tea.MouseWheelMsg:
		return m.wheel(mm)
	case tea.MouseMotionMsg:
		if m.dragging {
			m.sideW = max(16, min(mm.X+1, m.width/2))
		}
	case tea.MouseReleaseMsg:
		m.dragging = false
	}
	return nil
}

func (m *Model) isDouble(x, y int) bool {
	now := m.opts.Now()
	d := now.Sub(m.lastClick.at) < doubleClickWindow && m.lastClick.y == y && abs(m.lastClick.x-x) <= 1
	m.lastClick.at, m.lastClick.x, m.lastClick.y = now, x, y
	if d {
		m.lastClick.at = time.Time{}
	}
	return d
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (m *Model) click(mm tea.Mouse) tea.Cmd {
	x, y := mm.X, mm.Y
	double := mm.Button == tea.MouseLeft && m.isDouble(x, y)
	if m.popup != nil {
		return m.popupClick(mm)
	}
	if m.mode == modeBar {
		if r := m.compRect(); m.comp.open && r.contains(x, y) {
			if i := m.comp.top + y - r.y - 1; i >= 0 && i < len(m.comp.items) {
				m.acceptComp(i)
				if b := m.editBuffer(); b != nil {
					m.updateComp(b, false)
				}
			}
			return nil
		}
		if mr := m.mainRect(); !mr.contains(x, y) || y-mr.y > 1 {
			m.mode = modeNormal // clicking away discards the unapplied text
		}
	}
	m.keyState.Reset()
	m.whichKey = false

	if y == tabsY {
		for _, it := range m.tabLayout() {
			if x < it.x0 || x >= it.x1 {
				continue
			}
			switch {
			case it.idx < 0 && mm.Button == tea.MouseLeft:
				return m.openCollPicker()
			case it.idx >= 0 && mm.Button == tea.MouseMiddle:
				m.closeBuffer(it.idx)
			case it.idx >= 0 && mm.Button == tea.MouseLeft:
				m.switchTo(it.idx)
			}
			return nil
		}
		return nil
	}
	if mm.Button != tea.MouseLeft {
		return nil
	}

	if sr := m.sideRect(); m.sideVisible && sr.contains(x, y) {
		if x >= m.sideW-1 {
			m.dragging = true
			return nil
		}
		row := y - bodyTop - 1
		if row < 0 {
			m.openConnPicker()
			return nil
		}
		nodes := m.sideNodes()
		idx := m.sideTop + row
		if idx >= len(nodes) {
			return nil
		}
		m.focusSide, m.sideCursor = true, idx
		nd := nodes[idx]
		iconX := nd.depth*2 + 1
		if nd.kind == nodeColl && x >= iconX && x < iconX+2 {
			return m.toggleNode(nd)
		}
		return m.activateNode(nd)
	}

	mr := m.mainRect()
	if !mr.contains(x, y) {
		return nil
	}
	m.focusSide = false
	b := m.curBuf()
	if b == nil {
		return nil
	}
	rx := x - mr.x
	switch y - mr.y {
	case 0, 1: // query bar
		f := barFieldAt(mr.w, rx, y-mr.y)
		if cx := m.clearX(b, f, layoutBar(mr.w)[f]); cx >= 0 && rx >= cx && rx < cx+2 {
			return m.clearField(b, f)
		}
		if m.editing(b) {
			m.saveDraft()
			m.setField(f)
		} else {
			m.startEdit(b, f)
		}
		return nil
	case 2: // view switcher + paging
		items, _ := m.switcherLayout(b, mr.w)
		for _, it := range items {
			if rx < it.x0 || rx >= it.x1 {
				continue
			}
			switch it.what {
			case "table":
				b.View = viewTable
			case "tree":
				b.View = viewTree
			case "json":
				b.View = viewJSON
			case "indexes":
				b.View = viewIndexes
			case "prev":
				return m.page(b, movePrev)
			case "next":
				return m.page(b, moveNext)
			}
			m.syncView(b)
			return nil
		}
		return nil
	}

	cr := m.contentRect()
	switch b.View {
	case viewTree:
		row := y - cr.y - 1 // first content line is the column header
		nodes := b.treeNodes()
		idx := b.treeTop + row
		if row < 0 || idx >= len(nodes) {
			return nil
		}
		b.treeCursor = idx
		n := nodes[idx]
		b.CurRow = n.doc
		arrowX := n.depth * 2
		if n.container && (double || rx >= arrowX && rx < arrowX+2) {
			b.expanded[n.expKey()] = !b.expanded[n.expKey()]
		}
		return nil
	case viewJSON:
		row := y - cr.y - 1 // first content line is the page range
		if lines, _ := b.jsonPage(); row >= 0 && b.jsonView+row < len(lines) {
			b.setJSONCursor(b.jsonView + row)
		}
		return nil
	case viewIndexes:
		return nil
	}
	p := m.gridParams(b)
	g := grid.Layout(p)
	row, ok := g.RowAt(y-cr.y, b.Top, len(b.Rows))
	if !ok {
		return nil
	}
	col, ok := g.ColumnAt(x - cr.x)
	if !ok {
		if row < 0 || x-cr.x > g.RowNumW {
			return nil
		}
		col = b.CurCol
	}
	if row < 0 {
		if col < len(b.Columns) {
			return m.quickSort(b, b.Columns[col])
		}
		return nil
	}
	b.CurRow, b.CurCol = row, col
	if double {
		field := ""
		if v, f, ok := b.cellValue(); ok && (v.Type == bson.TypeEmbeddedDocument || v.Type == bson.TypeArray) {
			field = f
		}
		b.View = viewTree
		b.focusDocInTree(row, field)
	}
	return nil
}

func (m *Model) popupClick(mm tea.Mouse) tea.Cmd {
	r := m.popupRect()
	x, y := mm.X, mm.Y
	if f, ok := m.popup.(*connForm); ok {
		// never close the form by a stray click: it would lose the input
		if r.contains(x, y) && mm.Button == tea.MouseLeft {
			f.click(y - r.y)
		}
		return nil
	}
	if !r.contains(x, y) {
		m.popup = nil
		return nil
	}
	if mm.Button != tea.MouseLeft {
		return nil
	}
	switch p := m.popup.(type) {
	case *pickerPopup:
		if p.p.ClickRow(y - r.y - picker.ListTop) {
			it, _ := p.p.Selected()
			return m.pickerChoose(p, it)
		}
	case *helpPopup:
		m.helpClick(p, y-r.y-1)
	}
	return nil
}

func (m *Model) wheel(mm tea.Mouse) tea.Cmd {
	up := mm.Button == tea.MouseWheelUp
	down := mm.Button == tea.MouseWheelDown
	horizontal := mm.Button == tea.MouseWheelLeft || mm.Button == tea.MouseWheelRight || mm.Mod.Contains(tea.ModShift)
	d := 3
	if up || mm.Button == tea.MouseWheelLeft {
		d = -3
	}
	if m.popup != nil {
		switch p := m.popup.(type) {
		case *pickerPopup:
			p.p.Scroll(d)
		case *textPopup:
			p.scroll = max(p.scroll+d, 0)
		case *helpPopup:
			m.helpMove(p, d)
		}
		return nil
	}
	if m.mode == modeBar && m.comp.open {
		m.moveComp(d / 3)
		return nil
	}
	if !up && !down && !horizontal {
		return nil
	}
	if mm.Y == tabsY {
		m.tabLeft = max(m.tabLeft+d, 0) // tabLayout keeps it within the strip
		return nil
	}
	if sr := m.sideRect(); m.sideVisible && sr.contains(mm.X, mm.Y) {
		m.sideCursor += d
		m.clampSide(m.sideNodes())
		return nil
	}
	b := m.curBuf()
	if b == nil {
		return nil
	}
	switch b.View {
	case viewTree:
		m.treeAction(b, "tree.down", d)
		return nil
	case viewJSON:
		switch {
		case horizontal && d > 0:
			m.jsonAction(b, "json.right", 1)
		case horizontal:
			m.jsonAction(b, "json.left", 1)
		default:
			m.jsonAction(b, "json.down", d)
		}
		return nil
	case viewIndexes:
		m.indexAction(b, "index.down", d)
		return nil
	}
	if horizontal {
		step := 1
		if d < 0 {
			step = -1
		}
		b.CurCol = max(0, min(b.CurCol+step, len(b.Columns)-1))
		return nil
	}
	return m.moveRows(b, d)
}
