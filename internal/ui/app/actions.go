package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/tuikit/keys"
	"github.com/theduman/mongodiode/internal/tuikit/textinput"
)

func (m *Model) keyContext() string {
	if m.focusSide && m.sideVisible {
		return ctxSidebar
	}
	if b := m.curBuf(); b != nil {
		switch b.View {
		case viewTree:
			return ctxTree
		case viewJSON:
			return ctxJSON
		case viewIndexes:
			return ctxIndexes
		}
	}
	return ctxTable
}

// whichKeyDelay is how long a started key sequence (␣, g, …) waits before
// the hint with the possible next keys appears. Short enough to feel
// instant, long enough not to flash while typing a sequence quickly.
const whichKeyDelay = 150 * time.Millisecond

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if key == "ctrl+c" {
		if m.popup == nil && m.mode == modeNormal {
			if cmd, ok := m.cancelRunning(); ok {
				return cmd
			}
		}
		if m.quitAsked() {
			return tea.Quit
		}
		return m.askQuit()
	}
	m.forgetQuit()
	if m.popup != nil {
		return m.popupKey(key, msg.Text)
	}
	if m.mode == modeBar {
		return m.editKey(key, msg.Text)
	}
	if m.mode != modeNormal {
		return m.inputKey(key, msg.Text)
	}
	action, count, st := m.keymap.Feed(&m.keyState, key, m.keyContext())
	switch st {
	case keys.Pending:
		m.keySeq++
		m.whichKey = false
		seq := m.keySeq
		return tea.Tick(whichKeyDelay, func(time.Time) tea.Msg { return whichKeyMsg{seq: seq} })
	case keys.NoMatch:
		m.whichKey = false
		return nil
	}
	m.whichKey = false
	return m.do(action, count)
}

// askQuit answers the first ctrl+c: it is easy to press by accident, so only
// a second one quits, while the question is still on the screen. Any other key
// or a click takes it back.
func (m *Model) askQuit() tea.Cmd {
	m.keyState.Reset()
	m.whichKey = false
	cmd := m.setMsg("press ctrl+c again to quit", false)
	m.quitSeq = m.msgSeq
	return cmd
}

func (m *Model) quitAsked() bool { return m.msg != "" && m.quitSeq == m.msgSeq }

func (m *Model) forgetQuit() {
	if m.quitAsked() {
		m.msg = ""
	}
}

func newInput(prompt string) textinput.Model { return textinput.New(prompt) }

func (m *Model) do(action string, count int) tea.Cmd {
	n := max(count, 1)
	b := m.curBuf()
	switch action {
	case "picker.colls":
		return m.openCollPicker()
	case "picker.buffers":
		m.openBufferPicker()
		return nil
	case "picker.conns":
		m.openConnPicker()
		return nil
	case "sidebar.toggle":
		m.sideVisible = !m.sideVisible
		if !m.sideVisible {
			m.focusSide = false
		}
		return nil
	case "focus.sidebar":
		m.focusSide = m.sideVisible
		return nil
	case "focus.main":
		m.focusSide = false
		return nil
	case "focus.toggle":
		m.focusSide = !m.focusSide && m.sideVisible
		return nil
	case "buf.next":
		if len(m.buffers) > 0 {
			if count > 0 {
				m.switchTo(count - 1)
			} else {
				m.switchTo((m.cur + 1) % len(m.buffers))
			}
		}
		return nil
	case "buf.prev":
		if len(m.buffers) > 0 {
			m.switchTo((m.cur - n%len(m.buffers) + len(m.buffers)) % len(m.buffers))
		}
		return nil
	case "buf.close":
		m.closeBuffer(m.cur)
		return nil
	case "quit":
		if len(m.buffers) == 0 {
			return tea.Quit
		}
		m.closeBuffer(m.cur)
		return nil
	case "cmdline":
		m.mode, m.input = modeCommand, newInput(":")
		return nil
	case "help":
		m.openHelp()
		return nil
	case "esc":
		if cmd, ok := m.cancelRunning(); ok {
			return cmd
		}
		m.search = ""
		return nil
	case "colls.reload":
		return m.loadColls(m.active)
	case "side.down", "side.up", "side.top", "side.bottom", "side.halfdown", "side.halfup",
		"side.open", "side.expand", "side.collapse", "side.disconnect":
		return m.sideAction(action, n)
	}

	if b == nil {
		return nil
	}
	switch action {
	case "bar.query":
		m.startEdit(b, fQuery)
	case "bar.proj":
		m.startEdit(b, fProj)
	case "bar.sort":
		m.startEdit(b, fSort)
	case "query.clear":
		return m.clearField(b, fQuery)
	case "proj.clear":
		return m.clearField(b, fProj)
	case "sort.clear":
		return m.clearField(b, fSort)
	case "view.next":
		b.View = (b.View + 1) % viewCount
		m.syncView(b)
	case "view.prev":
		b.View = (b.View + viewCount - 1) % viewCount
		m.syncView(b)
	case "page.next":
		return m.page(b, moveNext)
	case "page.prev":
		return m.page(b, movePrev)
	case "page.first":
		return m.page(b, moveFirst)
	case "page.last":
		return m.page(b, moveLast)
	case "schema":
		m.openSchema(b)
	case "indexes":
		b.View = viewIndexes
	case "yank.doc":
		if doc, ok := b.curDoc(); ok {
			s, err := bsonfmt.DocShell(doc)
			if err != nil {
				return m.setMsg(err.Error(), true)
			}
			return m.copy(s, "document copied (shell format)")
		}
	case "refresh":
		mv := moveReload
		if len(b.Docs) == 0 {
			mv = moveFirst // e.g. after a cancelled query
		}
		return tea.Batch(m.loadMeta(b.Conn, b.DB, b.Coll, true), m.loadPage(b, mv))
	case "count.exact":
		return m.countExact(b)

	// table
	case "move.down":
		return m.moveRows(b, n)
	case "move.up":
		return m.moveRows(b, -n)
	case "move.left", "col.prev":
		b.CurCol = max(b.CurCol-n, 0)
	case "move.right", "col.next":
		b.CurCol = min(b.CurCol+n, max(len(b.Columns)-1, 0))
	case "col.first":
		b.CurCol = 0
	case "col.last":
		b.CurCol = max(len(b.Columns)-1, 0)
	case "row.first":
		b.CurRow = 0
	case "row.last":
		b.CurRow = max(len(b.Docs)-1, 0)
	case "half.down":
		b.Top += max(m.contentHeight()/2, 1) * n // the view moves with the cursor, like Vim
		return m.moveRows(b, max(m.contentHeight()/2, 1)*n)
	case "half.up":
		b.Top = max(b.Top-max(m.contentHeight()/2, 1)*n, 0)
		return m.moveRows(b, -max(m.contentHeight()/2, 1)*n)
	case "open.tree":
		if _, ok := b.curDoc(); ok {
			field := ""
			if v, f, ok := b.cellValue(); ok && (v.Type == bson.TypeEmbeddedDocument || v.Type == bson.TypeArray) {
				field = f
			}
			b.View = viewTree
			b.focusDocInTree(b.CurRow, field)
		}
	case "sort.quick":
		if b.CurCol < len(b.Columns) {
			return m.quickSort(b, b.Columns[b.CurCol])
		}
	case "search":
		m.mode, m.input = modeSearch, newInput("/")
	case "search.next":
		return m.searchNext(b, 1)
	case "search.prev":
		return m.searchNext(b, -1)

	// table + tree
	case "filter.quick":
		return m.quickFilter(b)
	case "follow":
		return m.follow(b)
	case "value.info":
		m.openValueInfo(b)
	case "yank.cell":
		if v, _, ok := m.currentValue(b); ok {
			return m.copy(valueText(v), "value copied")
		}
		if b.View == viewJSON {
			return m.setMsg(noJSONField, true)
		}
		return m.setMsg("this document has no fields", true)

	// tree
	case "tree.down", "tree.up", "tree.top", "tree.bottom", "tree.halfdown", "tree.halfup",
		"tree.toggle", "tree.open", "tree.close", "tree.openall", "tree.closeall":
		m.treeAction(b, action, n)

	// json
	case "json.down", "json.up", "json.halfdown", "json.halfup", "json.top", "json.bottom",
		"json.right", "json.left", "json.home":
		m.jsonAction(b, action, n)
	case "index.down", "index.up", "index.halfdown", "index.halfup", "index.top", "index.bottom":
		m.indexAction(b, action, n)
	case "doc.next":
		if b.CurRow < len(b.Docs)-1 {
			b.CurRow++
			b.jsonToDoc()
		} else if !b.AtEnd {
			return m.page(b, moveNext)
		}
	case "doc.prev":
		if b.CurRow > 0 {
			b.CurRow--
			b.jsonToDoc()
		}
	}
	return nil
}

// syncView keeps the selected document when switching views.
func (m *Model) syncView(b *Buffer) {
	switch b.View {
	case viewTree:
		for i, n := range b.treeNodes() {
			if n.doc == b.CurRow && n.path == "" {
				b.treeCursor = i
				break
			}
		}
	case viewJSON:
		b.jsonToDoc()
	}
}

func valueText(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeEmbeddedDocument, bson.TypeArray:
		s, err := bsonfmt.ValueJSON(v)
		if err == nil {
			return s
		}
	}
	return bsonfmt.Full(v)
}

// currentValue returns the value and dotted path under the cursor (table
// cell or tree node).
func (m *Model) currentValue(b *Buffer) (bson.RawValue, string, bool) {
	if b.View == viewJSON {
		r, ok := b.jsonField()
		return r.Value, r.Path, ok
	}
	if b.View == viewTree {
		n, ok := b.treeCurrent()
		if !ok || n.path == "" {
			return bson.RawValue{}, "", false
		}
		return n.v, n.path, true
	}
	return b.cellValue()
}

func (m *Model) moveRows(b *Buffer, d int) tea.Cmd {
	if len(b.Docs) == 0 {
		return nil
	}
	target := b.CurRow + d
	switch {
	case target >= len(b.Docs):
		if !b.AtEnd && !b.Loading && b.CurRow == len(b.Docs)-1 {
			return m.page(b, moveNext)
		}
		b.CurRow = len(b.Docs) - 1
	case target < 0:
		if !b.AtStart && !b.Loading && b.CurRow == 0 {
			return m.page(b, movePrev)
		}
		b.CurRow = 0
	default:
		b.CurRow = target
	}
	return nil
}

func (m *Model) page(b *Buffer, move pageMove) tea.Cmd {
	if b.Loading {
		return nil
	}
	switch move {
	case moveNext:
		if b.AtEnd {
			return m.setMsg("last page", false)
		}
	case movePrev:
		if b.AtStart {
			return m.setMsg("first page", false)
		}
	}
	return m.loadPage(b, move)
}

// quickSort cycles the sort on one column: ascending, descending, default.
func (m *Model) quickSort(b *Buffer, field string) tea.Cmd {
	field = strings.Split(field, ".")[0]
	cur := b.pagingKeys()[0]
	single := len(b.SortKeys) <= 1
	var keys []filter.SortKey
	switch {
	case single && cur.Field == field && !cur.Desc:
		keys = []filter.SortKey{{Field: field, Desc: true}}
	case single && cur.Field == field:
		// back to the default _id order
	default:
		keys = []filter.SortKey{{Field: field}}
	}
	return m.applySort(b, keys)
}

func (m *Model) applySort(b *Buffer, keys []filter.SortKey) tea.Cmd {
	if len(keys) == 1 && keys[0].Field == "_id" && !keys[0].Desc {
		keys = nil
	}
	b.SortKeys = keys
	b.Sort = filter.FormatSort(keys)
	return m.loadPage(b, moveFirst)
}

const noJSONField = "move the cursor to a line with a field"

func (m *Model) quickFilter(b *Buffer) tea.Cmd {
	v, path, ok := m.currentValue(b)
	if !ok && b.View == viewJSON {
		return m.setMsg(noJSONField, true)
	}
	if !ok {
		return m.setMsg("this document does not have this field", true)
	}
	switch v.Type {
	case bson.TypeEmbeddedDocument, bson.TypeArray:
		return m.setMsg("no quick filter for embedded documents/arrays; step into the field", true)
	}
	val, ok := filter.Value(v)
	if !ok {
		return m.setMsg(bsonfmt.TypeName(v)+": no quick filter for this type", true)
	}
	return m.applyQuery(b, filter.AddCondition(b.Query, path, val), filter.Key(path)+": "+val)
}

func (m *Model) countExact(b *Buffer) tea.Cmd {
	src := m.sources[b.Conn]
	if src == nil {
		return nil
	}
	uf, err := m.userFilter(b)
	if err != nil {
		return m.setMsg(err.Error(), true)
	}
	id, seq, db, coll := b.ID, b.Seq, b.DB, b.Coll
	ctx := b.newCountCtx()
	return tea.Batch(m.setMsg("counting… (esc: cancel)", false), func() tea.Msg {
		n, err := src.Count(ctx, db, coll, uf)
		return countMsg{bufID: id, seq: seq, n: n, err: err}
	})
}

// cancelRunning stops the current buffer's running queries; ok is false when
// nothing was running.
func (m *Model) cancelRunning() (tea.Cmd, bool) {
	b := m.curBuf()
	if b == nil || !b.running() {
		return nil, false
	}
	b.cancelQueries()
	return m.setMsg("query cancelled", false), true
}

// follow opens the document an ObjectId points to: userId → users, etc.
func (m *Model) follow(b *Buffer) tea.Cmd {
	v, path, ok := m.currentValue(b)
	if !ok || v.Type != bson.TypeObjectID {
		return m.setMsg("the cursor is not on an ObjectId", true)
	}
	oid := v.ObjectID().Hex()
	parts := strings.Split(path, ".")
	field := parts[len(parts)-1]
	if field == "_id" && len(parts) == 1 {
		return m.setMsg("this is the document's own _id", true)
	}
	var names []string
	for _, c := range m.colls[b.Conn] {
		if c.db == b.DB {
			names = append(names, c.name)
		}
	}
	if target := guessCollection(field, names); target != "" {
		return m.openColl(b.Conn, b.DB, target, true, idQuery(oid))
	}
	m.openFollowPicker(b, oid, field)
	return nil
}

func idQuery(oid string) string { return `{_id: ObjectId("` + oid + `")}` }

// guessCollection maps a reference field name to a collection name.
func guessCollection(field string, colls []string) string {
	base := field
	for _, suf := range []string{"_ids", "Ids", "_id", "Id", "ID"} {
		if strings.HasSuffix(base, suf) && len(base) > len(suf) {
			base = strings.TrimSuffix(base, suf)
			break
		}
	}
	base = strings.ToLower(base)
	cands := []string{base, base + "s", base + "es"}
	if strings.HasSuffix(base, "y") {
		cands = append(cands, strings.TrimSuffix(base, "y")+"ies")
	}
	for _, cand := range cands {
		for _, c := range colls {
			if strings.ToLower(c) == cand {
				return c
			}
		}
	}
	return ""
}

func (m *Model) copy(s, okMsg string) tea.Cmd {
	if err := m.opts.Clipboard(s); err != nil {
		return m.setMsg("copy failed: "+err.Error(), true)
	}
	return m.setMsg(okMsg, false)
}

// ---------------------------------------------------------------- search (table)

func (m *Model) searchHit(b *Buffer) func(r, c int) bool {
	term := strings.ToLower(m.searchTerm())
	if term == "" {
		return nil
	}
	return func(r, c int) bool {
		if r >= len(b.Rows) || c >= len(b.Rows[r]) {
			return false
		}
		return strings.Contains(strings.ToLower(b.Rows[r][c].Text), term)
	}
}

func (m *Model) jumpSearch(b *Buffer, dir int) tea.Cmd {
	hit := m.searchHit(b)
	if hit == nil || len(b.Rows) == 0 || len(b.Cols) == 0 {
		return nil
	}
	cols := len(b.Cols)
	total := len(b.Rows) * cols
	pos := b.CurRow*cols + b.CurCol
	for i := 1; i <= total; i++ {
		p := ((pos+dir*i)%total + total) % total
		if hit(p/cols, p%cols) {
			b.CurRow, b.CurCol = p/cols, p%cols
			return nil
		}
	}
	return m.setMsg("not found on this page: "+m.search, true)
}

// ---------------------------------------------------------------- command line

func (m *Model) inputKey(key, text string) tea.Cmd {
	switch key {
	case "esc":
		m.mode = modeNormal
		return nil
	case "enter":
		line := m.input.String()
		md := m.mode
		m.mode = modeNormal
		if md == modeSearch {
			m.search = line
			if b := m.curBuf(); b != nil && line != "" {
				return m.searchNext(b, 1)
			}
			return nil
		}
		return m.runCommand(line)
	case "backspace":
		if len(m.input.Value) == 0 {
			m.mode = modeNormal
			return nil
		}
	}
	m.input.HandleKey(key, text)
	return nil
}

func (m *Model) runCommand(line string) tea.Cmd {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return nil
	}
	arg := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
	b := m.curBuf()
	switch fields[0] {
	case "q", "quit", "bd", "bdelete":
		if len(m.buffers) == 0 && (fields[0] == "q" || fields[0] == "quit") {
			return tea.Quit
		}
		m.closeBuffer(m.cur)
	case "qa", "qall", "q!", "qa!":
		return tea.Quit
	case "bn", "bnext":
		return m.do("buf.next", 0)
	case "bp", "bprevious":
		return m.do("buf.prev", 0)
	case "b", "buffer":
		var n int
		if _, err := fmt.Sscan(arg, &n); err == nil {
			m.switchTo(n - 1)
		}
	case "e", "edit", "open":
		return m.openByName(arg)
	case "limit":
		var n int
		if _, err := fmt.Sscan(arg, &n); err != nil || n <= 0 {
			return m.setMsg("usage: :limit 200", true)
		}
		n = min(n, 2000)
		if b != nil {
			b.Limit = n
			return tea.Batch(m.loadPage(b, moveFirst), m.setMsg(fmt.Sprintf("page size: %d", n), false))
		}
	case "resample":
		if b != nil {
			return tea.Batch(m.loadMeta(b.Conn, b.DB, b.Coll, true), m.setMsg("resampling schema…", false))
		}
	case "conn", "connect":
		if arg == "" {
			m.openConnPicker()
			return nil
		}
		return m.connect(arg)
	case "count":
		return m.do("count.exact", 0)
	case "table", "tree", "json", "indexes":
		if b != nil {
			b.View = map[string]viewMode{"table": viewTable, "tree": viewTree, "json": viewJSON, "indexes": viewIndexes}[fields[0]]
			m.syncView(b)
		}
	case "noh", "nohlsearch":
		m.search = ""
	case "help", "h":
		m.openHelp()
	default:
		return m.setMsg("unknown command: "+fields[0], true)
	}
	return nil
}

func (m *Model) openByName(name string) tea.Cmd {
	if name == "" {
		return m.openCollPicker()
	}
	var hits []collRef
	for _, c := range m.colls[m.active] {
		if c.full() == name {
			return m.openColl(m.active, c.db, c.name, false, "")
		}
		if c.name == name {
			hits = append(hits, c)
		}
	}
	switch len(hits) {
	case 0:
		return m.setMsg("collection not found: "+name, true)
	case 1:
		return m.openColl(m.active, hits[0].db, hits[0].name, false, "")
	}
	return m.setMsg(fmt.Sprintf("%q exists in more than one database; type db.collection", name), true)
}

// paste types pasted text (bracketed paste) into the active text field: a
// popup's input or form field, the query fields, the command line or search.
// Line breaks and tabs become spaces; the fields are single-line.
func (m *Model) paste(content string) tea.Cmd {
	s := pasteText(content)
	switch {
	case s == "":
		return nil
	case m.popup != nil:
		return m.popupKey("paste", s)
	case m.mode == modeBar:
		return m.editKey("paste", s)
	case m.mode != modeNormal:
		return m.inputKey("paste", s)
	}
	return nil
}

func pasteText(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
