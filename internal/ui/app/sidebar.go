package app

import (
	"fmt"
	"github.com/theduman/mongodiode/internal/tuikit/spin"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
)

type nodeKind int

const (
	nodeConn nodeKind = iota
	nodeDB
	nodeColl
	nodeIndex
	nodeSchema
	nodeNote
)

type node struct {
	kind  nodeKind
	depth int
	conn  string
	db    string
	coll  string
	label string
	tag   string
}

func (n node) expandable() bool { return n.kind == nodeConn || n.kind == nodeDB || n.kind == nodeColl }

func (n node) key() string {
	switch n.kind {
	case nodeConn:
		return connKey(n.conn)
	case nodeDB:
		return dbKey(n.conn, n.db)
	}
	return collKey(n.conn, n.db, n.coll)
}

// Keys of m.expanded. Each includes the connection, so the same database on
// two connections opens and closes separately.
func connKey(conn string) string        { return "c:" + conn }
func dbKey(conn, db string) string      { return "d:" + conn + "\x00" + db }
func collKey(conn, db, c string) string { return "k:" + conn + "\x00" + db + "." + c }

// sideNodes flattens the visible tree: every open connection, in the order of
// the connections file, with its databases and collections.
func (m *Model) sideNodes() []node {
	var out []node
	for _, c := range m.opts.Conns {
		if _, ok := m.sources[c.Name]; ok {
			out = append(out, node{kind: nodeConn, conn: c.Name, label: c.Name, tag: c.Database})
			if m.expanded[connKey(c.Name)] {
				out = m.connNodes(out, c.Name)
			}
		}
	}
	if len(out) == 0 {
		return []node{{kind: nodeNote, label: "not connected — " + m.connHint()}}
	}
	return out
}

const loadingNote = "loading…"

// sideLoading reports whether the sidebar shows something still loading.
func (m *Model) sideLoading() bool {
	if !m.sideVisible {
		return false
	}
	for _, nd := range m.sideNodes() {
		if nd.kind == nodeNote && nd.label == loadingNote {
			return true
		}
	}
	return false
}

func (m *Model) connNodes(out []node, conn string) []node {
	colls, ok := m.colls[conn]
	if !ok {
		return append(out, node{kind: nodeNote, depth: 1, conn: conn, label: loadingNote})
	}
	if len(m.dbs[conn]) == 0 {
		return append(out, node{kind: nodeNote, depth: 1, conn: conn, label: "(no databases)"})
	}
	for _, db := range m.dbs[conn] {
		out = append(out, node{kind: nodeDB, depth: 1, conn: conn, db: db, label: db})
		if !m.expanded[dbKey(conn, db)] {
			continue
		}
		for _, c := range colls {
			if c.db != db {
				continue
			}
			n := node{kind: nodeColl, depth: 2, conn: conn, db: db, coll: c.name, label: c.name}
			switch {
			case c.view:
				n.tag = "view"
			case c.est >= 0:
				n.tag = humanCount(c.est)
			}
			out = append(out, n)
			if !m.expanded[n.key()] {
				continue
			}
			cm := m.meta[metaKey(conn, db, c.name)]
			if cm == nil {
				out = append(out, node{kind: nodeNote, depth: 3, conn: conn, label: loadingNote})
				continue
			}
			for _, ix := range cm.indexes {
				var keys []string
				for _, k := range ix.Keys {
					keys = append(keys, k.Field)
				}
				lbl := "⚡ " + strings.Join(keys, ", ")
				tag := ""
				if ix.Unique {
					tag = "unique"
				}
				if ix.TTL != nil {
					tag = strings.TrimSpace(tag + " TTL")
				}
				out = append(out, node{kind: nodeIndex, depth: 3, conn: conn, db: db, coll: c.name, label: lbl, tag: tag})
			}
			out = append(out, node{kind: nodeSchema, depth: 3, conn: conn, db: db, coll: c.name,
				label: fmt.Sprintf("Schema (%d fields)", len(cm.schema.Fields))})
		}
	}
	return out
}

// revealConn puts the sidebar cursor on a connection's node.
func (m *Model) revealConn(conn string) {
	nodes := m.sideNodes()
	for i, n := range nodes {
		if n.kind == nodeConn && n.conn == conn {
			m.sideCursor = i
			break
		}
	}
	m.clampSide(nodes)
}

func (m *Model) sideHeight() int { return max(m.bodyHeight()-1, 1) }

func (m *Model) clampSide(nodes []node) {
	m.sideCursor = max(0, min(m.sideCursor, len(nodes)-1))
	h := m.sideHeight()
	if m.sideCursor < m.sideTop {
		m.sideTop = m.sideCursor
	}
	if m.sideCursor >= m.sideTop+h {
		m.sideTop = m.sideCursor - h + 1
	}
	m.sideTop = max(0, min(m.sideTop, max(len(nodes)-h, 0)))
}

func (m *Model) sideAction(action string, n int) tea.Cmd {
	nodes := m.sideNodes()
	m.clampSide(nodes)
	half := max(m.sideHeight()/2, 1)
	switch action {
	case "side.down":
		m.sideCursor += n
	case "side.up":
		m.sideCursor -= n
	case "side.halfdown":
		m.sideCursor += half * n
		m.sideTop += half * n // the view moves with the cursor, like Vim
	case "side.halfup":
		m.sideCursor -= half * n
		m.sideTop = max(m.sideTop-half*n, 0)
	case "side.top":
		m.sideCursor = 0
	case "side.bottom":
		m.sideCursor = len(nodes) - 1
	case "side.open":
		return m.activateNode(nodes[m.sideCursor])
	case "side.disconnect":
		if nd := nodes[m.sideCursor]; nd.kind == nodeConn {
			return m.disconnect(nd.conn)
		}
		return m.setMsg("x disconnects: move to a connection", true)
	case "side.expand":
		nd := nodes[m.sideCursor]
		if nd.expandable() && !m.expanded[nd.key()] {
			return m.toggleNode(nd)
		}
		if nd.expandable() {
			m.sideCursor++
		}
	case "side.collapse":
		nd := nodes[m.sideCursor]
		if nd.expandable() && m.expanded[nd.key()] {
			m.toggleNode(nd)
		} else {
			for i := m.sideCursor - 1; i >= 0; i-- {
				if nodes[i].depth < nd.depth {
					m.sideCursor = i
					break
				}
			}
		}
	}
	m.clampSide(m.sideNodes())
	return nil
}

// toggleNode opens or closes a node; its connection becomes the active one.
func (m *Model) toggleNode(nd node) tea.Cmd {
	if nd.conn != "" {
		m.active = nd.conn
	}
	k := nd.key()
	m.expanded[k] = !m.expanded[k]
	if nd.kind == nodeColl && m.expanded[k] {
		return m.loadMeta(nd.conn, nd.db, nd.coll, false)
	}
	return nil
}

func (m *Model) activateNode(nd node) tea.Cmd {
	switch nd.kind {
	case nodeConn, nodeDB:
		return m.toggleNode(nd)
	case nodeColl:
		return m.openColl(nd.conn, nd.db, nd.coll, false, "")
	case nodeSchema:
		m.openSchemaFor(nd.conn, nd.db, nd.coll)
	case nodeIndex:
		m.openIndexesFor(nd.conn, nd.db, nd.coll)
	}
	return nil
}

func (m *Model) sideTitle() string {
	if m.active == "" {
		return "not connected"
	}
	if c, ok := m.connByName(m.active); ok && c.Database != "" {
		return m.active + " · " + c.Database
	}
	return m.active
}

func (m *Model) renderSidebar(w, h int) []string {
	nodes := m.sideNodes()
	m.clampSide(nodes)
	lines := []string{padTo(style.Title.Render(ansi.Truncate(" Connections", w, "…")), w)}
	for i := 0; i < h-1; i++ {
		idx := m.sideTop + i
		if idx >= len(nodes) {
			lines = append(lines, strings.Repeat(" ", w))
			continue
		}
		lines = append(lines, m.renderNode(nodes[idx], w, idx == m.sideCursor))
	}
	return lines
}

func (m *Model) renderNode(nd node, w int, sel bool) string {
	icon := "  "
	if nd.expandable() {
		icon = "▸ "
		if m.expanded[nd.key()] {
			icon = "▾ "
		}
	}
	ls := style.Base
	switch nd.kind {
	case nodeConn:
		ls = style.Bold
		if nd.conn == m.active {
			ls = ls.Foreground(style.Accent)
		}
	case nodeDB:
		ls = style.Bold
	case nodeIndex:
		ls = lipglossFg(style.Yellow)
	case nodeSchema:
		ls = lipglossFg(style.Purple)
	case nodeNote:
		ls = style.Dim
	}
	if b := m.curBuf(); b != nil && nd.kind == nodeColl && b.DB == nd.db && b.Coll == nd.coll && b.Conn == nd.conn {
		ls = ls.Foreground(style.Accent)
	}
	label := termtext.Line(nd.label) // database, collection and field names
	if nd.kind == nodeNote && label == loadingNote {
		label = spin.Frame(m.opts.Now()) + " " + label
	}
	left := strings.Repeat("  ", nd.depth) + icon + label
	tag := termtext.Line(nd.tag)
	avail := w - 2 - ansi.StringWidth(tag)
	if ansi.StringWidth(left) > avail {
		left = ansi.Truncate(left, avail, "…")
	}
	bg := func(s lipglossStyle) lipglossStyle { return s }
	if sel {
		bg = style.Sel
		if m.focusSide {
			bg = style.Cur
		}
	}
	gap := max(w-1-ansi.StringWidth(left)-ansi.StringWidth(tag), 0)
	out := bg(ls).Render(" "+left) + bg(style.Base).Render(strings.Repeat(" ", gap)) + bg(style.Dim).Render(tag)
	return ansi.Truncate(out, w, "")
}
