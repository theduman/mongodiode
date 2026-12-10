package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
)

// ---------------------------------------------------------------- tree view

type tnode struct {
	doc       int
	path      string // dotted path inside the document ("" = the document itself)
	key       string
	depth     int
	v         bson.RawValue
	container bool
	children  int
}

func (n tnode) expKey() string { return strconv.Itoa(n.doc) + "/" + n.path }

func childCount(v bson.RawValue) int {
	switch v.Type {
	case bson.TypeEmbeddedDocument:
		e, _ := v.Document().Elements()
		return len(e)
	case bson.TypeArray:
		vs, _ := v.Array().Values()
		return len(vs)
	}
	return 0
}

func (b *Buffer) treeNodes() []tnode {
	var out []tnode
	for i, d := range b.Docs {
		root := tnode{doc: i, key: fmt.Sprintf("(%d)", int(b.Offset)+i+1), v: bson.RawValue{Type: bson.TypeEmbeddedDocument, Value: d}, container: true}
		root.children = childCount(root.v)
		out = append(out, root)
		if b.expanded[root.expKey()] {
			out = b.appendChildren(out, i, "", d, 1)
		}
	}
	return out
}

func (b *Buffer) appendChildren(out []tnode, doc int, prefix string, v bson.Raw, depth int) []tnode {
	elems, err := v.Elements()
	if err != nil {
		return out
	}
	isArray := false
	if len(elems) > 0 {
		if _, err := strconv.Atoi(elems[0].Key()); err == nil && prefix != "" {
			isArray = b.isArrayPath(doc, prefix)
		}
	}
	for _, e := range elems {
		key := e.Key()
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if isArray {
			key = "[" + key + "]"
		}
		val := e.Value()
		n := tnode{doc: doc, path: path, key: key, depth: depth, v: val}
		if val.Type == bson.TypeEmbeddedDocument || val.Type == bson.TypeArray {
			n.container = true
			n.children = childCount(val)
		}
		out = append(out, n)
		if n.container && b.expanded[n.expKey()] {
			var inner bson.Raw
			if val.Type == bson.TypeArray {
				inner = bson.Raw(val.Array())
			} else {
				inner = val.Document()
			}
			out = b.appendChildren(out, doc, path, inner, depth+1)
		}
	}
	return out
}

func (b *Buffer) isArrayPath(doc int, path string) bool {
	v, ok := bsonfmt.Lookup(b.Docs[doc], path)
	return ok && v.Type == bson.TypeArray
}

func (b *Buffer) clampTree(nodes []tnode, h int) {
	b.treeCursor = max(0, min(b.treeCursor, len(nodes)-1))
	if b.treeCursor < b.treeTop {
		b.treeTop = b.treeCursor
	}
	if b.treeCursor >= b.treeTop+h {
		b.treeTop = b.treeCursor - h + 1
	}
	b.treeTop = max(0, min(b.treeTop, max(len(nodes)-h, 0)))
	if len(nodes) > 0 {
		b.CurRow = nodes[b.treeCursor].doc
	}
}

// focusDocInTree moves the tree cursor to document doc and opens it; if
// field is set, that field is expanded and selected.
func (b *Buffer) focusDocInTree(doc int, field string) {
	b.expanded[strconv.Itoa(doc)+"/"] = true
	if field != "" {
		b.expanded[strconv.Itoa(doc)+"/"+field] = true
	}
	for i, n := range b.treeNodes() {
		if n.doc == doc && n.path == field {
			b.treeCursor = i
			return
		}
	}
}

func (m *Model) treeAction(b *Buffer, action string, n int) {
	nodes := b.treeNodes()
	if len(nodes) == 0 {
		return
	}
	h := m.contentHeight()
	b.clampTree(nodes, h)
	cur := nodes[b.treeCursor]
	switch action {
	case "tree.down":
		b.treeCursor += n
	case "tree.up":
		b.treeCursor -= n
	case "tree.halfdown":
		b.treeCursor += max(h/2, 1) * n
		b.treeTop += max(h/2, 1) * n // the view moves with the cursor, like Vim
	case "tree.halfup":
		b.treeCursor -= max(h/2, 1) * n
		b.treeTop = max(b.treeTop-max(h/2, 1)*n, 0)
	case "tree.top":
		b.treeCursor = 0
	case "tree.bottom":
		b.treeCursor = len(nodes) - 1
	case "tree.toggle":
		if cur.container {
			b.expanded[cur.expKey()] = !b.expanded[cur.expKey()]
		}
	case "tree.open":
		if cur.container {
			if b.expanded[cur.expKey()] {
				if cur.children > 0 {
					b.treeCursor++
				}
			} else {
				b.expanded[cur.expKey()] = true
			}
		}
	case "tree.close":
		if cur.container && b.expanded[cur.expKey()] {
			b.expanded[cur.expKey()] = false
		} else {
			for i := b.treeCursor - 1; i >= 0; i-- {
				if nodes[i].depth < cur.depth {
					b.treeCursor = i
					break
				}
			}
		}
	case "tree.openall":
		for i, d := range b.Docs {
			b.expanded[strconv.Itoa(i)+"/"] = true
			walkContainers(d, "", 1, func(p string) { b.expanded[strconv.Itoa(i)+"/"+p] = true })
		}
	case "tree.closeall":
		b.expanded = map[string]bool{}
		b.treeCursor = 0
		for i, n := range b.treeNodes() {
			if n.doc == cur.doc {
				b.treeCursor = i
				break
			}
		}
	}
	b.clampTree(b.treeNodes(), h)
}

func walkContainers(d bson.Raw, prefix string, depth int, visit func(string)) {
	if depth > 3 {
		return
	}
	elems, _ := d.Elements()
	for _, e := range elems {
		p := e.Key()
		if prefix != "" {
			p = prefix + "." + p
		}
		v := e.Value()
		switch v.Type {
		case bson.TypeEmbeddedDocument:
			visit(p)
			walkContainers(v.Document(), p, depth+1, visit)
		case bson.TypeArray:
			visit(p)
			walkContainers(bson.Raw(v.Array()), p, depth+1, visit)
		}
	}
}

// treeCurrent returns the node under the tree cursor.
func (b *Buffer) treeCurrent() (tnode, bool) {
	nodes := b.treeNodes()
	if b.treeCursor < 0 || b.treeCursor >= len(nodes) {
		return tnode{}, false
	}
	return nodes[b.treeCursor], true
}

const treeTypeW = 10

func (m *Model) renderTree(b *Buffer, w, h int) []string {
	nodes := b.treeNodes()
	b.clampTree(nodes, h-1)
	keyW := max(w*2/5, 16)
	valW := max(w-keyW-treeTypeW-2, 8)
	head := style.Header.Render(padTo("Key", keyW)) + " " + style.Header.Render(padTo("Value", valW)) + " " + style.Header.Render(padTo("Type", treeTypeW))
	lines := []string{head}
	re := m.searchRe()
	for i := 0; i < h-1; i++ {
		idx := b.treeTop + i
		if idx >= len(nodes) {
			break
		}
		n := nodes[idx]
		sel := idx == b.treeCursor
		arrow := "  "
		if n.container {
			arrow = "▸ "
			if b.expanded[n.expKey()] {
				arrow = "▾ "
			}
		}
		key := strings.Repeat("  ", n.depth) + arrow + termtext.Line(n.key)
		val := ""
		switch {
		case n.path == "":
			id := ""
			if v, ok := bsonfmt.Lookup(b.Docs[n.doc], "_id"); ok {
				id = bsonfmt.Cell(v)
			}
			val = fmt.Sprintf("{ _id: %s }  %d fields", id, n.children)
		case n.v.Type == bson.TypeEmbeddedDocument:
			val = fmt.Sprintf("{ %d fields }", n.children)
		case n.v.Type == bson.TypeArray:
			val = fmt.Sprintf("[ %d items ]", n.children)
		default:
			val = bsonfmt.Cell(n.v)
		}
		typ := bsonfmt.TypeName(n.v)
		if n.path == "" {
			typ = "document"
		}
		ks, vs, ts := style.Base, style.Base, style.Dim
		if n.path == "" {
			ks = style.Bold
		} else if n.v.Type == bson.TypeNull {
			vs = style.Null
		}
		if re != nil {
			if kh, vh := treeNodeHit(re, n); kh || vh {
				if kh {
					ks = style.Match
				}
				if vh {
					vs = style.Match
				}
			}
		}
		if sel {
			hl := style.Sel
			if !m.focusSide && m.popup == nil {
				hl = style.Cur
			}
			ks, vs, ts = hl(ks), hl(vs), hl(ts)
		}
		line := ks.Render(padTo(ansi.Truncate(key, keyW, "…"), keyW)) + vs.Render(" "+padTo(ansi.Truncate(val, valW, "…"), valW)+" ") + ts.Render(padTo(typ, treeTypeW))
		lines = append(lines, line)
	}
	if len(nodes) == 0 {
		lines = append(lines, style.Dim.Render(" (no documents)"))
	}
	return lines
}

// ---------------------------------------------------------------- JSON view

// jsonPage renders every document of the page as JSON, one after another.
// starts[i] is the index of document i's first line. It is cached per page.
func (b *Buffer) jsonPage() (lines []string, starts []int) {
	if len(b.Docs) > 0 && len(b.jsonFor) == len(b.Docs) && &b.jsonFor[0] == &b.Docs[0] {
		return b.jsonLines, b.jsonStarts
	}
	var refs []bsonfmt.LineRef
	lines, starts = nil, nil
	for _, doc := range b.Docs {
		starts = append(starts, len(lines))
		s, r, err := bsonfmt.DocShellRefs(doc)
		if err != nil {
			s, r = err.Error(), []bsonfmt.LineRef{{}}
		}
		lines = append(lines, strings.Split(s, "\n")...)
		refs = append(refs, r...)
	}
	b.jsonFor, b.jsonLines, b.jsonRefs, b.jsonStarts, b.jsonHit = b.Docs, lines, refs, starts, 0
	return lines, starts
}

// jsonCursor is the cursor's line on the page: line jsonScroll of document
// CurRow.
func (b *Buffer) jsonCursor() int {
	lines, starts := b.jsonPage()
	if len(starts) == 0 {
		return 0
	}
	b.CurRow = max(0, min(b.CurRow, len(starts)-1))
	end := len(lines)
	if b.CurRow+1 < len(starts) {
		end = starts[b.CurRow+1]
	}
	b.jsonScroll = max(0, min(b.jsonScroll, end-starts[b.CurRow]-1))
	return starts[b.CurRow] + b.jsonScroll
}

// setJSONCursor moves the cursor to a line of the page; the document it is
// in becomes the current one (J/K, yy, switching views use it).
func (b *Buffer) setJSONCursor(line int) {
	lines, starts := b.jsonPage()
	if len(starts) == 0 {
		return
	}
	line = max(0, min(line, len(lines)-1))
	doc := 0
	for i, st := range starts {
		if st <= line {
			doc = i
		}
	}
	b.CurRow, b.jsonScroll = doc, line-starts[doc]
}

// jsonToDoc puts the cursor on document CurRow's first line and shows that
// line at the top.
func (b *Buffer) jsonToDoc() { b.jsonScroll, b.jsonSnap = 0, true }

// jsonTop is the first visible line of a view h lines high, scrolled so the
// cursor is visible.
func (b *Buffer) jsonTop(h int) int {
	lines, _ := b.jsonPage()
	cur := b.jsonCursor()
	switch {
	case b.jsonSnap:
		b.jsonView, b.jsonSnap = cur, false
	case cur < b.jsonView:
		b.jsonView = cur
	case cur >= b.jsonView+h:
		b.jsonView = cur - h + 1
	}
	b.jsonView = max(0, min(b.jsonView, max(len(lines)-h, 0)))
	return b.jsonView
}

// jsonField is the field on the cursor's line; ok is false on lines without
// one (braces).
func (b *Buffer) jsonField() (bsonfmt.LineRef, bool) {
	cur := b.jsonCursor()
	if cur >= len(b.jsonRefs) || b.jsonRefs[cur].Path == "" {
		return bsonfmt.LineRef{}, false
	}
	return b.jsonRefs[cur], true
}

// jsonAction moves the JSON view's cursor; the view follows it.
func (m *Model) jsonAction(b *Buffer, action string, n int) {
	lines, _ := b.jsonPage()
	if len(lines) == 0 {
		return
	}
	h := max(m.contentHeight()-1, 1)
	b.jsonTop(h)
	cur := b.jsonCursor()
	switch action {
	case "json.down":
		cur += n
	case "json.up":
		cur -= n
	case "json.halfdown":
		b.jsonView += h / 2 * n // the view moves with the cursor, like Vim
		cur += h / 2 * n
	case "json.halfup":
		b.jsonView = max(b.jsonView-h/2*n, 0)
		cur -= h / 2 * n
	case "json.top":
		cur = 0
	case "json.bottom":
		cur = len(lines) - 1
	case "json.right":
		b.jsonLeft += 4 * n
	case "json.left":
		b.jsonLeft = max(b.jsonLeft-4*n, 0)
	case "json.home":
		b.jsonLeft = 0
	}
	if action == "json.right" || action == "json.left" || action == "json.home" {
		return
	}
	b.jsonHit = 0 // n continues from the cursor, not from the last match
	b.setJSONCursor(cur)
}

var (
	jsonKeyRe  = regexp.MustCompile(`^(\s*)("(?:[^"\\]|\\.)*")(\s*:\s*)(.*)$`)
	jsonCallRe = regexp.MustCompile(`^([A-Z][A-Za-z]*\()(.*)(\))$`) // ObjectId("…"), NumberLong(7)
	jsonNumRe  = regexp.MustCompile(`^-?\d+(\.\d+)?([eE][+-]?\d+)?,?$`)
)

func highlightJSONValue(v string) string {
	t := strings.TrimSuffix(v, ",")
	comma := ""
	if len(t) != len(v) {
		comma = ","
	}
	switch {
	case strings.HasPrefix(t, `"`):
		return lipglossFg(style.Green).Render(t) + style.Dim.Render(comma)
	case t == "true" || t == "false" || t == "null" || t == "undefined" || t == "NaN" || t == "Infinity" || t == "-Infinity":
		return lipglossFg(style.Purple).Render(t) + style.Dim.Render(comma)
	case jsonCallRe.MatchString(t):
		mm := jsonCallRe.FindStringSubmatch(t)
		arg := lipglossFg(style.Yellow).Render(mm[2])
		if strings.HasPrefix(mm[2], `"`) {
			arg = lipglossFg(style.Green).Render(mm[2])
		}
		return style.AccentS.Render(mm[1]) + arg + style.AccentS.Render(mm[3]) + style.Dim.Render(comma)
	case strings.HasPrefix(t, "/"):
		return lipglossFg(style.Red).Render(t) + style.Dim.Render(comma)
	case jsonNumRe.MatchString(v):
		return lipglossFg(style.Yellow).Render(t) + style.Dim.Render(comma)
	}
	return style.Dim.Render(v)
}

func highlightJSON(line string) string {
	if mm := jsonKeyRe.FindStringSubmatch(line); mm != nil {
		return mm[1] + lipglossFg(style.Cyan).Render(mm[2]) + style.Dim.Render(mm[3]) + highlightJSONValue(mm[4])
	}
	trimmed := strings.TrimLeft(line, " ")
	return line[:len(line)-len(trimmed)] + highlightJSONValue(trimmed)
}

func (m *Model) renderJSON(b *Buffer, w, h int) []string {
	lines, starts := b.jsonPage()
	out := []string{style.Base.Render(" " + b.rangeText())}
	if len(lines) == 0 {
		return append(out, style.Dim.Render(" (no documents)"))
	}
	rows := max(h-1, 1)
	top := b.jsonTop(rows)
	gutW := len(fmt.Sprint(len(b.Docs))) + 2
	avail := max(w-gutW, 1)
	widest := 0
	for i := top; i < top+rows && i < len(lines); i++ {
		widest = max(widest, ansi.StringWidth(lines[i]))
	}
	b.jsonLeft = max(0, min(b.jsonLeft, widest-avail))
	re := m.searchRe()
	cur, focused := b.jsonCursor(), !m.focusSide && m.popup == nil
	doc := 0
	for i := top; i < top+rows && i < len(lines); i++ {
		for doc+1 < len(starts) && starts[doc+1] <= i {
			doc++
		}
		gut := strings.Repeat(" ", gutW)
		if i == starts[doc] {
			gs := style.Dim
			if doc == b.CurRow {
				gs = style.AccentS
			}
			gut = gs.Render(fmt.Sprintf("%*d ", gutW-1, doc+1))
		}
		if i == cur && focused {
			out = append(out, gut+style.Cursor.Render(padTo(ansi.Cut(lines[i], b.jsonLeft, b.jsonLeft+avail), avail)))
			continue
		}
		text := highlightJSON(lines[i])
		if re != nil && re.MatchString(lines[i]) {
			text = markHits(lines[i], re, i == b.jsonHit-1)
		}
		out = append(out, gut+ansi.Cut(text, b.jsonLeft, b.jsonLeft+avail))
	}
	return out
}
