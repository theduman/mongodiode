package app

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/tuikit/keys"
	"github.com/theduman/mongodiode/internal/tuikit/picker"
	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
)

type pickerKind int

const (
	pkColls pickerKind = iota
	pkBuffers
	pkConns
	pkFollow
	pkFormDB // database list of the connection form
)

type pickerPopup struct {
	kind  pickerKind
	p     *picker.Model
	bufID int
	oid   string
	form  *connForm // pkFormDB: the form to return to
	del   string    // pkConns: connection waiting for a second ctrl-r to be deleted
}

type collValue struct{ conn, db, coll string }

type textPopup struct {
	title  string
	lines  []string
	scroll int
}

// ---------------------------------------------------------------- pickers

// openCollPicker searches the collections of every open connection; the
// active connection's collections come first. With more than one connection
// open, each item starts with its connection's name.
func (m *Model) openCollPicker() tea.Cmd {
	conns := m.openConns()
	if len(conns) == 0 {
		m.openConnPicker()
		return nil
	}
	var items []picker.Item
	for _, conn := range conns {
		colls, ok := m.colls[conn]
		if !ok {
			continue
		}
		for _, c := range colls {
			label := termtext.Line(c.full())
			if len(conns) > 1 {
				label = conn + " · " + label
			}
			// only the collection name is searched, not the connection or database
			it := picker.Item{Label: label, MatchFrom: len(label) - len(termtext.Line(c.name)), Value: collValue{conn, c.db, c.name}}
			switch {
			case c.view:
				it.Detail = "view"
			case c.est >= 0:
				it.Detail = fmt.Sprintf("%d", c.est)
				if c.est >= 10_000 {
					it.Detail = "~" + humanCount(c.est)
				}
			}
			if i := m.existingBuffer(conn, c.db, c.name); i >= 0 {
				it.Tag = fmt.Sprintf("[%d]", i+1)
			}
			items = append(items, it)
		}
	}
	if items == nil {
		return m.setMsg("collections are not loaded yet", true)
	}
	title := "Find collection"
	if len(conns) == 1 {
		title += " — " + conns[0]
	}
	m.popup = &pickerPopup{kind: pkColls, p: picker.New(title, items)}
	return nil
}

// openConns returns the open connections: the active one first, then the
// others in the order of the connections file.
func (m *Model) openConns() []string {
	var out []string
	if _, ok := m.sources[m.active]; ok {
		out = append(out, m.active)
	}
	for _, c := range m.opts.Conns {
		if _, ok := m.sources[c.Name]; ok && c.Name != m.active {
			out = append(out, c.Name)
		}
	}
	return out
}

func (m *Model) openBufferPicker() {
	var items []picker.Item
	for _, id := range m.mru {
		b, i := m.bufByID(id)
		if b == nil {
			continue
		}
		it := picker.Item{Label: fmt.Sprintf("%d %s", i+1, b.Title()), Detail: b.Conn + " · " + termtext.Line(b.FullName()), Value: b.ID}
		if b.Query != "" {
			it.Detail += " · " + b.Query
		}
		if i == m.cur {
			it.Tag = "●"
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		m.setMsg("no open buffers", false)
		return
	}
	p := picker.New("Buffers", items)
	if len(items) > 1 {
		p.Move(1)
	}
	p.Hint = "1-9 go to buffer · ⏎ open · esc close"
	m.popup = &pickerPopup{kind: pkBuffers, p: p}
}

const connPickerHint = "⏎ connect · ctrl-a new · ctrl-e edit · ctrl-r delete · ctrl-x disconnect"

func (m *Model) openConnPicker() {
	var items []picker.Item
	for _, c := range m.opts.Conns {
		it := picker.Item{Label: c.Name, Detail: c.Redacted(), Value: c.Name}
		if c.Database != "" {
			it.Detail += " · " + c.Database
		}
		if _, ok := m.sources[c.Name]; ok {
			it.Tag = "● connected"
		}
		items = append(items, it)
	}
	p := picker.New("Choose connection", items)
	p.Hint = connPickerHint
	m.popup = &pickerPopup{kind: pkConns, p: p}
}

func (m *Model) openFollowPicker(b *Buffer, oid, field string) {
	var items []picker.Item
	for _, c := range m.colls[b.Conn] {
		if c.db == b.DB && !c.view {
			items = append(items, picker.Item{Label: termtext.Line(c.name), Value: collValue{b.Conn, c.db, c.name}})
		}
	}
	title := fmt.Sprintf("%s → which collection? (_id = %s…)", field, oid[:6])
	m.popup = &pickerPopup{kind: pkFollow, p: picker.New(title, items), bufID: b.ID, oid: oid}
}

// ---------------------------------------------------------------- info popups

func (m *Model) openSchema(b *Buffer) { m.openSchemaFor(b.Conn, b.DB, b.Coll) }

func (m *Model) openSchemaFor(conn, db, coll string) {
	cm := m.meta[metaKey(conn, db, coll)]
	if cm == nil {
		m.setMsg("schema is not sampled yet", true)
		return
	}
	lines := []string{style.Dim.Render(fmt.Sprintf("%d documents sampled (first and last half by _id) · :resample to refresh", cm.schema.Docs)), ""}
	pathW := 10
	for _, f := range cm.schema.Fields {
		pathW = max(pathW, min(ansi.StringWidth(termtext.Line(f.Path)), 36))
	}
	lines = append(lines, style.Header.Render(padTo("Field", pathW))+"  "+style.Header.Render(padTo("Seen", 6))+"  "+style.Header.Render("Types"))
	for _, f := range cm.schema.Fields {
		pct := 0
		if cm.schema.Docs > 0 {
			pct = f.Count * 100 / cm.schema.Docs
		}
		occ := 0 // occurrences (an array of documents counts each element)
		for _, c := range f.Types {
			occ += c
		}
		var types []string
		for t, c := range f.Types {
			types = append(types, fmt.Sprintf("%s %d%%", t, (c*100+occ/2)/max(occ, 1)))
		}
		sort.Strings(types)
		path := termtext.Line(f.Path) // field names come from the documents
		name := padTo(ansi.Truncate(path, pathW, "…"), pathW)
		ns := style.Base
		if cm.indexed(f.Path) {
			ns = lipglossFg(style.Yellow)
			name = padTo(ansi.Truncate("⚡"+path, pathW, "…"), pathW)
		}
		lines = append(lines, ns.Render(name)+"  "+style.Muted.Render(padTo(fmt.Sprintf("%d%%", pct), 6))+"  "+strings.Join(types, ", "))
	}
	m.popup = &textPopup{title: "Schema — " + termtext.Line(db+"."+coll), lines: lines}
}

func (m *Model) openIndexes(b *Buffer) { m.openIndexesFor(b.Conn, b.DB, b.Coll) }

func (m *Model) openIndexesFor(conn, db, coll string) {
	if m.isView(conn, db, coll) {
		m.setMsg(termtext.Line(coll)+" is a view: views have no indexes", false)
		return
	}
	cm := m.meta[metaKey(conn, db, coll)]
	if cm == nil {
		m.setMsg("indexes are not loaded yet", true)
		return
	}
	var lines []string
	for _, ix := range cm.indexes {
		var keys []string
		for _, k := range ix.Keys {
			keys = append(keys, termtext.Line(k.Field+": "+k.Dir))
		}
		u := ""
		if ix.Unique {
			u = style.Warn.Render(" unique ")
		}
		lines = append(lines, lipglossFg(style.Yellow).Render("⚡ "+termtext.Line(ix.Name))+"  "+style.Base.Render("{ "+strings.Join(keys, ", ")+" }")+" "+u)
	}
	lines = append(lines, "", style.Dim.Render("Filters and sorts that start with these fields can use an index."))
	m.popup = &textPopup{title: "Indexes — " + termtext.Line(db+"."+coll), lines: lines}
}

func (m *Model) openValueInfo(b *Buffer) {
	v, path, ok := m.currentValue(b)
	if !ok {
		m.setMsg("this document does not have this field", true)
		return
	}
	lines := []string{
		style.Muted.Render("Field  ") + style.Bold.Render(termtext.Line(path)),
		style.Muted.Render("Type   ") + bsonfmt.TypeName(v),
	}
	if cm := m.metaFor(b); cm != nil {
		if f, ok := cm.schema.Field(path); ok {
			lines = append(lines, style.Muted.Render("Schema ")+fmt.Sprintf("in %d/%d documents", f.Count, cm.schema.Docs))
		}
		if cm.indexed(path) {
			lines = append(lines, style.Muted.Render("Index  ")+lipglossFg(style.Yellow).Render("⚡ indexed"))
		}
	}
	if v.Type == bson.TypeObjectID {
		lines = append(lines, style.Muted.Render("Time   ")+v.ObjectID().Timestamp().Local().Format("2006-01-02 15:04:05")+style.Dim.Render("  (from the ObjectId)"))
	}
	lines = append(lines, "", style.Muted.Render("Value"))
	lines = append(lines, strings.Split(termtext.Block(valueText(v)), "\n")...)
	m.popup = &textPopup{title: "Value: " + termtext.Line(path), lines: lines}
}

// helpGroups is everything the help screen lists. docs/keys.md is generated
// from it (TestKeysDoc), so the two cannot drift apart.
func (m *Model) helpGroups() []keys.HelpGroup {
	groups := m.keymap.Help(
		[]keys.Section{{Key: "space", Title: "␣ Space (leader)"}, {Key: "g", Title: "g"}, {Key: "y", Title: "y — copy"}, {Key: "z", Title: "z — tree folds"}, {Key: "ctrl+w", Title: "ctrl-w — focus"}},
		[]keys.Section{{Key: "", Title: "General"}, {Key: ctxJSON, Title: "JSON"}, {Key: ctxTable, Title: "Table"}, {Key: ctxTree, Title: "Tree"}, {Key: ctxSidebar, Title: "Sidebar"}},
	)
	groups = append(groups,
		keys.HelpGroup{Title: "Commands", Rows: []keys.HelpRow{
			{Keys: ":q", Desc: "Close the buffer (quit when none is open)"},
			{Keys: ":qa", Desc: "Quit"},
			{Keys: ":bd", Desc: "Close the buffer"},
			{Keys: ":bn  :bp", Desc: "Next / previous buffer"},
			{Keys: ":b N", Desc: "Go to buffer N"},
			{Keys: ":e coll", Desc: "Open a collection by name"},
			{Keys: ":limit N", Desc: "Documents per page"},
			{Keys: ":count", Desc: "Exact count (with the filter)"},
			{Keys: ":resample", Desc: "Read the sample documents for the schema again"},
			{Keys: ":json :table :tree", Desc: "Switch the view"},
			{Keys: ":conn name", Desc: "Connect (without a name: connection list)"},
			{Keys: ":noh", Desc: "Clear the search highlight"},
			{Keys: ":h", Desc: "This help"},
		}},
		keys.HelpGroup{Title: "Connections", Rows: []keys.HelpRow{
			{Keys: "␣c", Desc: "Connection list (⏎ connects or switches)"},
			{Keys: "ctrl-a", Desc: "New connection (in the list)"},
			{Keys: "ctrl-e", Desc: "Edit the selected connection (in the list)"},
			{Keys: "ctrl-r", Desc: "Delete the selected connection: press twice (in the list)"},
			{Keys: "ctrl-t", Desc: "Test the connection without saving (in the form)"},
			{Keys: "ctrl-x", Desc: "Disconnect the selected connection (in the list)"},
			{Keys: "esc  ctrl-c", Desc: "Cancel the running query (the server stops it too)"},
		}},
		keys.HelpGroup{Title: "Mouse", Rows: []keys.HelpRow{
			{Keys: "click", Desc: "Select"},
			{Keys: "double click", Desc: "Open the document in Tree"},
			{Keys: "click header", Desc: "Sort by the field"},
			{Keys: "wheel", Desc: "Scroll"},
			{Keys: "shift+wheel", Desc: "Scroll sideways"},
			{Keys: "click a view name", Desc: "Switch the view (JSON / Table / Tree)"},
			{Keys: "click ◀ ▶", Desc: "Previous / next page"},
			{Keys: "click a bar field", Desc: "Edit Query / Projection / Sort / Skip / Limit"},
			{Keys: "click ✕", Desc: "Clear that field"},
			{Keys: "middle click tab", Desc: "Close the tab"},
			{Keys: "drag sidebar edge", Desc: "Resize the sidebar"},
			{Keys: "Option/Shift+drag", Desc: "Select text (iTerm2, Ghostty …)"},
		}},
	)
	return groups
}

func (m *Model) openHelp() {
	groups := m.helpGroups()
	keyW := 6
	for _, g := range groups {
		for _, r := range g.Rows {
			keyW = max(keyW, min(ansi.StringWidth(r.Keys), 18))
		}
	}
	var lines []string
	for _, g := range groups {
		lines = append(lines, style.Title.Render(g.Title))
		for _, r := range g.Rows {
			lines = append(lines, "  "+style.AccentS.Render(padTo(r.Keys, keyW))+"  "+r.Desc)
		}
		lines = append(lines, "")
	}
	lines = lines[:len(lines)-1] // no blank line after the last group
	// the popup is min(96, width-4) wide with 4 cells of border/padding
	m.popup = &textPopup{title: "Help", lines: wrapLines(lines, min(96, m.width-4)-4)}
}

// ---------------------------------------------------------------- geometry & render

func (m *Model) popupRect() rect {
	w := min(96, m.width-4)
	h := m.height - 4
	switch p := m.popup.(type) {
	case *pickerPopup:
		h = min(max(12, m.height*2/3), m.height-2)
		w = min(90, m.width-4)
	case *textPopup:
		h = min(len(p.lines)+2, m.height-2)
	case *connForm:
		w, h = m.formSize(p)
	}
	return rect{(m.width - w) / 2, max((m.height-h)/2, 0), w, h}
}

func (m *Model) renderPopup() (string, rect) {
	r := m.popupRect()
	switch p := m.popup.(type) {
	case *pickerPopup:
		return p.p.View(r.w, r.h), r
	case *textPopup:
		return renderTextBox(p.title, p.lines, &p.scroll, r.w, r.h), r
	case *connForm:
		return m.renderForm(p, r.w, r.h), r
	}
	return "", r
}

func renderTextBox(title string, lines []string, scroll *int, w, h int) string {
	inner, rows := w-4, max(h-2, 1)
	*scroll = max(0, min(*scroll, max(len(lines)-rows, 0)))
	var out []string
	for i := 0; i < rows && *scroll+i < len(lines); i++ {
		out = append(out, ansi.Truncate(lines[*scroll+i], inner, "…"))
	}
	if len(lines) > rows {
		title = fmt.Sprintf("%s  %d/%d", title, *scroll+1, len(lines)-rows+1)
	}
	return picker.Titled(style.Popup.Width(w).Height(h).Render(strings.Join(out, "\n")), title)
}

// ---------------------------------------------------------------- keys

func (m *Model) popupKey(key, text string) tea.Cmd {
	switch p := m.popup.(type) {
	case *connForm:
		return m.formKey(p, key, text)
	case *pickerPopup:
		if p.kind == pkConns && key == "ctrl+r" {
			it, ok := p.p.Selected()
			if !ok {
				return nil
			}
			name := it.Value.(string)
			if p.del != name { // the first ctrl-r only asks
				p.del = name
				p.p.Hint = "ctrl-r again: delete " + name + " · any other key: keep it"
				return nil
			}
			cur := p.p.Cursor
			cmd := m.deleteConn(name)
			if len(m.opts.Conns) == 0 {
				m.openConnForm("")
				return cmd
			}
			m.openConnPicker()
			m.popup.(*pickerPopup).p.Cursor = min(cur, len(m.opts.Conns)-1)
			return cmd
		}
		if p.kind == pkConns && p.del != "" {
			p.del, p.p.Hint = "", connPickerHint
		}
		if p.kind == pkConns && key == "ctrl+x" {
			it, ok := p.p.Selected()
			if !ok {
				return nil
			}
			cmd := m.disconnect(it.Value.(string))
			cur := p.p.Cursor
			m.openConnPicker()
			m.popup.(*pickerPopup).p.Cursor = cur
			return cmd
		}
		if p.kind == pkConns && (key == "ctrl+e" || key == "ctrl+a") {
			name := ""
			if it, ok := p.p.Selected(); ok && key == "ctrl+e" {
				name = it.Value.(string)
			}
			m.openConnForm(name)
			return nil
		}
		// ␣b then 1-9 goes straight to that buffer, as long as nothing is typed
		if p.kind == pkBuffers && p.p.Query() == "" && len(key) == 1 && key >= "1" && key <= "9" {
			if i := int(key[0] - '1'); i < len(m.buffers) {
				m.popup = nil
				m.switchTo(i)
				return nil
			}
		}
		switch p.p.HandleKey(key, text) {
		case picker.Cancel:
			m.popup = nil
			if p.kind == pkFormDB {
				m.popup = p.form
			}
		case picker.Select:
			it, _ := p.p.Selected()
			return m.pickerChoose(p, it)
		}
	case *textPopup:
		if !m.scrollKey(&p.scroll, key, len(p.lines)) && (key == "esc" || key == "q" || key == "enter") {
			m.popup = nil
		}
	}
	return nil
}

func (m *Model) scrollKey(scroll *int, key string, n int) bool {
	page := max(m.popupRect().h/2, 1)
	switch key {
	case "j", "down":
		*scroll++
	case "k", "up":
		*scroll--
	case "ctrl+d", "pgdown":
		*scroll += page
	case "ctrl+u", "pgup":
		*scroll -= page
	case "g", "home":
		*scroll = 0
	case "G", "end":
		*scroll = n
	default:
		return false
	}
	*scroll = max(*scroll, 0)
	return true
}

func (m *Model) pickerChoose(p *pickerPopup, it picker.Item) tea.Cmd {
	m.popup = nil
	switch p.kind {
	case pkColls:
		v := it.Value.(collValue)
		return m.openColl(v.conn, v.db, v.coll, true, "") // the finder always opens a new buffer
	case pkBuffers:
		if _, i := m.bufByID(it.Value.(int)); i >= 0 {
			m.switchTo(i)
		}
	case pkFormDB:
		p.form.fields[ffDatabase].in.SetValue(it.Value.(string))
		p.form.focus = ffDatabase + 1 // so ⏎ saves next
		m.popup = p.form
	case pkConns:
		name := it.Value.(string)
		return m.connect(name)
	case pkFollow:
		v := it.Value.(collValue)
		return m.openColl(v.conn, v.db, v.coll, true, idQuery(p.oid))
	}
	return nil
}

// wrapLines wraps lines wider than w at spaces; continuation lines keep the
// line's indent plus two spaces.
func wrapLines(lines []string, w int) []string {
	var out []string
	for _, l := range lines {
		if ansi.StringWidth(l) <= w {
			out = append(out, l)
			continue
		}
		text := strings.TrimLeft(l, " ")
		indent := l[:len(l)-len(text)]
		for i, part := range strings.Split(ansi.Wrap(text, max(w-len(indent)-2, 10), ""), "\n") {
			if i > 0 {
				part = "  " + part
			}
			out = append(out, indent+part)
		}
	}
	return out
}
