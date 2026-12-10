package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
	"github.com/theduman/mongodiode/internal/tuikit/textinput"
)

// The query bar is Studio 3T's: Query on the first row; Projection, Sort,
// Skip and Limit on the second. Every field is typed text (mongo shell
// syntax) with completion for field names, operators and values.

const (
	fQuery = iota
	fProj
	fSort
	fSkip
	fLimit
	nFields
)

var fieldLabels = [nFields]string{"Query", "Projection", "Sort", "Skip", "Limit"}

const maxCompRows = 8

type compItem struct {
	text   string // inserted text
	label  string // shown text
	detail string
	kind   byte // 'f' field, 'o' operator, 'v' value
	back   int  // cursor ends this many runes before the end of text
}

type completion struct {
	open  bool
	items []compItem
	sel   int
	top   int
	start int // rune index in the input where the replaced word starts
}

// ---------------------------------------------------------------- state

func (m *Model) editBuffer() *Buffer {
	b, _ := m.bufByID(m.editBuf)
	return b
}

func (m *Model) editing(b *Buffer) bool { return m.mode == modeBar && m.editBuf == b.ID }

// fieldValue is the applied text of a field ("" = not set).
func (b *Buffer) fieldValue(f int) string {
	switch f {
	case fQuery:
		return b.Query
	case fProj:
		return b.Proj
	case fSort:
		return b.Sort
	case fSkip:
		if b.Skip > 0 {
			return strconv.Itoa(b.Skip)
		}
	case fLimit:
		if b.Limit > 0 && b.Limit != DefaultLimit {
			return strconv.Itoa(b.Limit)
		}
	}
	return ""
}

func (m *Model) startEdit(b *Buffer, f int) {
	m.editBuf = b.ID
	for i := range nFields {
		m.drafts[i] = b.fieldValue(i)
	}
	m.focusSide = false
	m.mode = modeBar
	m.setField(f)
}

func (m *Model) setField(f int) {
	m.field = f
	m.input = textinput.New("")
	m.input.SetValue(m.drafts[f])
	if m.drafts[f] == "" && f <= fSort {
		m.input.SetValue("{}")
		m.input.Pos = 1
	}
	m.comp = completion{}
}

func (m *Model) saveDraft() { m.drafts[m.field] = m.input.String() }

func (m *Model) editKey(key, text string) tea.Cmd {
	b := m.editBuffer()
	if b == nil {
		m.mode = modeNormal
		return nil
	}
	if m.comp.open {
		switch key {
		case "up", "ctrl+p":
			m.moveComp(-1)
			return nil
		case "down", "ctrl+n":
			m.moveComp(1)
			return nil
		case "tab", "enter":
			m.acceptComp(m.comp.sel)
			m.updateComp(b, false)
			return nil
		case "esc":
			m.comp.open = false
			return nil
		}
	}
	switch key {
	case "esc":
		m.mode = modeNormal // drafts are discarded
		return nil
	case "enter":
		m.saveDraft()
		return m.applyDrafts(b)
	case "tab":
		m.saveDraft()
		m.setField((m.field + 1) % nFields)
		return nil
	case "shift+tab":
		m.saveDraft()
		m.setField((m.field + nFields - 1) % nFields)
		return nil
	case "ctrl+space", "ctrl+@":
		m.updateComp(b, true)
		return nil
	}
	if (m.field == fSkip || m.field == fLimit) && text != "" && strings.Trim(text, "0123456789") != "" {
		return nil
	}
	if m.field <= fSort && m.autoPair(text) {
		m.updateComp(b, false)
		return nil
	}
	if m.input.HandleKey(key, text) {
		m.updateComp(b, false)
	}
	return nil
}

// autoPair closes { and [ as they are typed and steps over a typed closer.
func (m *Model) autoPair(text string) bool {
	v, pos := m.input.Value, m.input.Pos
	switch text {
	case "{", "[":
		closer := map[string]rune{"{": '}', "[": ']'}[text]
		m.input.Value = append(append(append([]rune{}, v[:pos]...), rune(text[0]), closer), v[pos:]...)
		m.input.Pos = pos + 1
		return true
	case "}", "]":
		if pos < len(v) && v[pos] == rune(text[0]) {
			m.input.Pos++
			return true
		}
	}
	return false
}

// barState is the parsed content of all five fields.
type barState struct {
	query, proj, sort string
	filter            bson.D
	sortKeys          []filter.SortKey
	skip, limit       int
}

// normText drops text that parses to an empty document ("{}" → "").
func normText(s string) string {
	s = strings.TrimSpace(s)
	if d, err := filter.Parse(s); err == nil && len(d) == 0 {
		return ""
	}
	return s
}

// parseBar validates the texts; on error it returns the field at fault.
func parseBar(texts [nFields]string) (barState, int, error) {
	var st barState
	var err error
	if st.filter, err = filter.Parse(texts[fQuery]); err != nil {
		return st, fQuery, err
	}
	if err := readonly.CheckFilter(st.filter); err != nil {
		return st, fQuery, err
	}
	if st.sortKeys, err = filter.ParseSort(texts[fSort]); err != nil {
		return st, fSort, err
	}
	var sortFields []string
	for _, k := range filter.PagingKeys(st.sortKeys) {
		sortFields = append(sortFields, k.Field)
	}
	p, err := filter.ParseProjection(texts[fProj], sortFields)
	if err != nil {
		return st, fProj, err
	}
	if err := readonly.CheckFilter(p.Doc); err != nil {
		return st, fProj, err
	}
	if s := strings.TrimSpace(texts[fSkip]); s != "" {
		if st.skip, err = strconv.Atoi(s); err != nil || st.skip < 0 {
			return st, fSkip, fmt.Errorf("must be 0 or a positive integer: %q", s)
		}
	}
	st.limit = DefaultLimit
	if s := strings.TrimSpace(texts[fLimit]); s != "" {
		if st.limit, err = strconv.Atoi(s); err != nil || st.limit < 1 || st.limit > readonly.MaxLimit {
			return st, fLimit, fmt.Errorf("must be between 1 and %d: %q", readonly.MaxLimit, s)
		}
	}
	st.query, st.proj, st.sort = normText(texts[fQuery]), normText(texts[fProj]), normText(texts[fSort])
	return st, -1, nil
}

func (m *Model) applyDrafts(b *Buffer) tea.Cmd {
	st, bad, err := parseBar(m.drafts)
	if err != nil {
		m.setField(bad)
		return m.setMsg(fieldLabels[bad]+": "+err.Error(), true)
	}
	m.mode = modeNormal
	queryChanged := st.query != b.Query
	if !queryChanged && st.proj == b.Proj && st.sort == b.Sort && st.skip == b.Skip && st.limit == b.limit() {
		return nil
	}
	b.Query, b.Proj, b.Sort, b.Skip, b.Limit = st.query, st.proj, st.sort, st.skip, st.limit
	b.SortKeys = st.sortKeys
	if queryChanged {
		m.resetTotal(b)
	}
	return m.loadPage(b, moveFirst)
}

func (m *Model) resetTotal(b *Buffer) {
	b.Exact, b.Total = false, -1
	if b.Query == "" {
		b.Total = m.collEstimate(b.Conn, b.DB, b.Coll)
	}
}

// applyQuery sets the query text (quick filter, clear) and reloads.
func (m *Model) applyQuery(b *Buffer, q, note string) tea.Cmd {
	d, err := filter.Parse(q)
	if err == nil {
		err = readonly.CheckFilter(d)
	}
	if err != nil {
		return m.setMsg("Query: "+err.Error(), true)
	}
	b.Query = normText(q)
	m.resetTotal(b)
	cmds := []tea.Cmd{m.loadPage(b, moveFirst)}
	if note != "" {
		cmds = append(cmds, m.setMsg("filter: "+note, false))
	}
	return tea.Batch(cmds...)
}

func (m *Model) clearField(b *Buffer, f int) tea.Cmd {
	switch f {
	case fQuery:
		if b.Query != "" {
			return m.applyQuery(b, "", "")
		}
	case fProj:
		if b.Proj != "" {
			b.Proj = ""
			return m.loadPage(b, moveReload)
		}
	case fSort:
		if b.Sort != "" || len(b.SortKeys) > 0 {
			return m.applySort(b, nil)
		}
	}
	return nil
}

// ---------------------------------------------------------------- completion

type barCtx int

const (
	ctxNone barCtx = iota
	ctxKey
	ctxValue
)

// scanContext reads the text before the cursor word: is a key or a value
// being typed, which key does the value belong to, and how deep is it.
func scanContext(before []rune) (ctx barCtx, key string, depth int) {
	var stack []rune
	var inStr rune
	var last rune
	var tok, cur strings.Builder
	for i := 0; i < len(before); i++ {
		r := before[i]
		if inStr != 0 {
			switch {
			case r == '\\' && i+1 < len(before):
				i++
				cur.WriteRune(before[i])
			case r == inStr:
				inStr, last = 0, '"'
				tok.Reset()
				tok.WriteString(cur.String())
			default:
				cur.WriteRune(r)
			}
			continue
		}
		switch r {
		case '"', '\'':
			inStr = r
			cur.Reset()
		case '{', '[':
			stack = append(stack, r)
			last = r
		case '}', ']':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			last = r
		case ':':
			key = tok.String()
			last = ':'
		case ',':
			last = ','
		case ' ', '\t', '\n':
			if last == 'w' {
				last = 'W' // a finished word
			}
		default:
			if last != 'w' {
				tok.Reset()
			}
			tok.WriteRune(r)
			last = 'w'
		}
	}
	if inStr != 0 {
		return ctxNone, "", 0
	}
	top := rune(0)
	if len(stack) > 0 {
		top = stack[len(stack)-1]
	}
	switch {
	case (top == '{' || top == 0) && (last == 0 || last == '{' || last == ','):
		return ctxKey, "", len(stack)
	case last == ':':
		return ctxValue, key, len(stack)
	case top == '[' && (last == '[' || last == ','):
		return ctxValue, key, len(stack)
	}
	return ctxNone, "", len(stack)
}

func isKeyRune(r rune) bool {
	return r == '_' || r == '$' || r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
}

var topOps = []compItem{
	{text: "$and: [{}]", label: "$and", detail: "all match", back: 2},
	{text: "$or: [{}]", label: "$or", detail: "any matches", back: 2},
	{text: "$nor: [{}]", label: "$nor", detail: "none match", back: 2},
}

var fieldOps = []compItem{
	{text: "$eq: ", label: "$eq", detail: "="}, {text: "$ne: ", label: "$ne", detail: "≠"},
	{text: "$gt: ", label: "$gt", detail: ">"}, {text: "$gte: ", label: "$gte", detail: "≥"},
	{text: "$lt: ", label: "$lt", detail: "<"}, {text: "$lte: ", label: "$lte", detail: "≤"},
	{text: "$in: []", label: "$in", detail: "one of the list", back: 1}, {text: "$nin: []", label: "$nin", detail: "not in the list", back: 1},
	{text: "$exists: ", label: "$exists", detail: "field exists or not"}, {text: "$type: ", label: "$type", detail: "BSON type"},
	{text: `$regex: ""`, label: "$regex", detail: "pattern", back: 1}, {text: "$size: ", label: "$size", detail: "array length"},
	{text: "$all: []", label: "$all", detail: "array has all", back: 1}, {text: "$elemMatch: {}", label: "$elemMatch", detail: "an array element matches", back: 1},
	{text: "$not: {}", label: "$not", detail: "negate", back: 1},
}

var valueHelpers = []compItem{
	{text: `ObjectId("")`, label: `ObjectId("…")`, back: 2}, {text: `ISODate("")`, label: `ISODate("…")`, detail: "2026-12-05", back: 2},
	{text: "true", label: "true"}, {text: "false", label: "false"}, {text: "null", label: "null"},
	{text: "{$in: []}", label: "{$in: […]}", back: 2}, {text: "{$exists: true}", label: "{$exists: true}"},
	{text: "{$ne: }", label: "{$ne: …}", back: 1}, {text: "{$gt: }", label: "{$gt: …}", back: 1}, {text: "{$lt: }", label: "{$lt: …}", back: 1},
	{text: "//i", label: "/regex/i", detail: "case-insensitive", back: 2},
}

var typeNames = []string{"string", "number", "int", "long", "double", "decimal", "bool", "date", "objectId", "array", "object", "null"}

// fieldItems lists sampled field paths (or the page's columns).
func (m *Model) fieldItems(b *Buffer) []compItem {
	cm := m.metaFor(b)
	var items []compItem
	if cm != nil && len(cm.schema.Fields) > 0 {
		for _, f := range cm.schema.Fields {
			detail := f.Dominant()
			if cm.indexed(f.Path) {
				detail += " · ⚡"
			}
			items = append(items, compItem{text: filter.Key(f.Path) + ": ", label: termtext.Line(f.Path), detail: detail, kind: 'f'})
		}
		return items
	}
	for _, c := range b.Columns {
		items = append(items, compItem{text: filter.Key(c) + ": ", label: termtext.Line(c), kind: 'f'})
	}
	return items
}

// pageValues offers the distinct values of a field on the current page.
func pageValues(b *Buffer, path string) []compItem {
	var items []compItem
	seen := map[string]bool{}
	for _, d := range b.Docs {
		v, ok := bsonfmt.Lookup(d, path)
		if !ok {
			continue
		}
		txt, ok := filter.Value(v)
		if !ok || seen[txt] || len(txt) > 60 {
			continue
		}
		seen[txt] = true
		items = append(items, compItem{text: txt, label: termtext.Line(txt), detail: bsonfmt.TypeName(v), kind: 'v'})
		if len(items) == 20 {
			break
		}
	}
	return items
}

func (m *Model) updateComp(b *Buffer, force bool) {
	if m.field == fSkip || m.field == fLimit {
		m.comp = completion{}
		return
	}
	text, pos := m.input.Value, m.input.Pos
	start := pos
	for start > 0 && isKeyRune(text[start-1]) {
		start--
	}
	prefix := string(text[start:pos])
	ctx, key, depth := scanContext(text[:start])
	quoted := false
	if ctx == ctxNone && start > 0 && (text[start-1] == '"' || text[start-1] == '\'') {
		// a value being typed inside quotes: complete it including the quote
		if c, k, d := scanContext(text[:start-1]); c == ctxValue {
			ctx, key, depth, quoted = c, k, d, true
			start--
		}
	}
	var items []compItem
	autoOpen := false
	switch ctx {
	case ctxKey:
		if !strings.HasPrefix(prefix, "$") {
			items = m.fieldItems(b)
		}
		if m.field == fQuery {
			if depth <= 1 {
				items = append(items, topOps...)
			} else {
				items = append(items, fieldOps...)
			}
		}
	case ctxValue:
		switch {
		case m.field == fSort:
			items, autoOpen = []compItem{{text: "1", label: "1", detail: "ascending ▲", kind: 'v'}, {text: "-1", label: "-1", detail: "descending ▼", kind: 'v'}}, true
		case m.field == fProj:
			items, autoOpen = []compItem{{text: "1", label: "1", detail: "show", kind: 'v'}, {text: "0", label: "0", detail: "hide", kind: 'v'}}, true
		case key == "$exists":
			items, autoOpen = []compItem{{text: "true", label: "true", kind: 'v'}, {text: "false", label: "false", kind: 'v'}}, true
		case key == "$type":
			for _, t := range typeNames {
				items = append(items, compItem{text: `"` + t + `"`, label: `"` + t + `"`, kind: 'v'})
			}
			autoOpen = true
		case !strings.HasPrefix(key, "$") || key == "$eq" || key == "$ne" || key == "$in" || key == "$nin":
			field := key
			if strings.HasPrefix(key, "$") {
				field = parentKey(text[:start])
			}
			items = pageValues(b, field)
			autoOpen = len(items) > 0 && !strings.HasPrefix(key, "$") && depth <= 1
			if !quoted {
				items = append(items, valueHelpers...)
			}
		}
	}
	if quoted {
		var vs []compItem
		for _, it := range items {
			if strings.HasPrefix(it.text, `"`) {
				vs = append(vs, it)
			}
		}
		items = vs
	}
	items = rankComp(items, prefix)
	if len(items) == 0 || (!force && prefix == "" && !quoted && !autoOpen) {
		m.comp = completion{}
		return
	}
	if len(items) == 1 && strings.EqualFold(strings.Trim(items[0].label, `"`), prefix) && !force {
		m.comp = completion{}
		return
	}
	m.comp = completion{open: true, items: items, start: start}
}

// parentKey finds the field an operator belongs to: {status: {$in: [ → status.
func parentKey(before []rune) string {
	depth := 0
	for i := len(before) - 1; i >= 0; i-- {
		switch before[i] {
		case '}', ']':
			depth++
		case '{', '[':
			if depth > 0 {
				depth--
				continue
			}
			if before[i] == '{' {
				// the key before this object: …key: {
				_, k, _ := scanContext(before[:i])
				if k != "" && !strings.HasPrefix(k, "$") {
					return k
				}
			}
		}
	}
	return ""
}

// rankComp keeps prefix matches first, then substring matches.
func rankComp(items []compItem, prefix string) []compItem {
	p := strings.ToLower(strings.Trim(prefix, `"'`))
	if p == "" {
		return items
	}
	var first, rest []compItem
	for _, it := range items {
		l := strings.ToLower(strings.Trim(it.label, `"`))
		switch {
		case strings.HasPrefix(l, p):
			first = append(first, it)
		case strings.Contains(l, p):
			rest = append(rest, it)
		}
	}
	return append(first, rest...)
}

func (m *Model) moveComp(d int) {
	n := len(m.comp.items)
	if n == 0 {
		return
	}
	m.comp.sel = (m.comp.sel + d + n) % n
	if m.comp.sel < m.comp.top {
		m.comp.top = m.comp.sel
	}
	if m.comp.sel >= m.comp.top+maxCompRows {
		m.comp.top = m.comp.sel - maxCompRows + 1
	}
}

func (m *Model) acceptComp(i int) {
	if i < 0 || i >= len(m.comp.items) {
		return
	}
	it := m.comp.items[i]
	v, pos := m.input.Value, m.input.Pos
	end := pos
	for end < len(v) && isKeyRune(v[end]) {
		end++
	}
	if it.kind == 'v' && end < len(v) && (v[end] == '"' || v[end] == '\'') {
		end++ // replace the closing quote too
	}
	ins := it.text
	rest := strings.TrimLeft(string(v[end:]), " ")
	if strings.HasSuffix(ins, ": ") && strings.HasPrefix(rest, ":") {
		ins = strings.TrimSuffix(ins, ": ") // the colon is already there
	}
	r := []rune(ins)
	nv := append(append(append([]rune{}, v[:m.comp.start]...), r...), v[end:]...)
	m.input.Value, m.input.Pos = nv, m.comp.start+len(r)-it.back
	m.comp = completion{}
}

// ---------------------------------------------------------------- layout & render

type fieldBox struct{ x, y, w int }

const labelW = 12 // " Projection "

// layoutBar places the five fields: Query on row 0; Projection, Sort, Skip
// and Limit on row 1 (labels sit before each box).
func layoutBar(w int) [nFields]fieldBox {
	var l [nFields]fieldBox
	l[fQuery] = fieldBox{labelW, 0, max(w-labelW, 4)}
	const skipW, limitW = 7, 6
	avail := max(w-labelW-len(" Sort ")-len(" Skip ")-skipW-len(" Limit ")-limitW, 16)
	projW := avail * 55 / 100
	sortW := avail - projW
	x := labelW
	l[fProj] = fieldBox{x, 1, projW}
	x += projW + len(" Sort ")
	l[fSort] = fieldBox{x, 1, sortW}
	x += sortW + len(" Skip ")
	l[fSkip] = fieldBox{x, 1, skipW}
	x += skipW + len(" Limit ")
	l[fLimit] = fieldBox{x, 1, limitW}
	return l
}

// clearX is the x of a field's ✕, or -1.
func (m *Model) clearX(b *Buffer, f int, bx fieldBox) int {
	if f > fSort || b.fieldValue(f) == "" || m.editing(b) {
		return -1
	}
	return bx.x + bx.w - 2
}

func (m *Model) fieldText(b *Buffer, f int) string {
	switch {
	case !m.editing(b):
		return b.fieldValue(f)
	case f == m.field:
		return m.input.String()
	}
	return m.drafts[f]
}

var placeholders = [nFields]string{"{}", "{}", "{}", "0", strconv.Itoa(DefaultLimit)}

func (m *Model) renderField(b *Buffer, f int, bx fieldBox) string {
	on := m.editing(b) && m.field == f
	contentW := bx.w - 2
	clear := m.clearX(b, f, bx) >= 0
	if clear {
		contentW -= 2
	}
	var body string
	text := m.fieldText(b, f)
	switch {
	case on:
		body = m.input.View(contentW, true, style.Base)
	case text == "":
		body = style.Dim.Render(placeholders[f])
	default:
		body = highlightQuery(ansi.Truncate(text, contentW, "…"))
	}
	out := " " + padTo(body, contentW)
	if clear {
		out += " " + style.ErrorText.Render("✕")
	}
	bg := style.BgAlt
	if on {
		bg = style.BgSel
	}
	return lipgloss.NewStyle().Background(bg).Render(padTo(out+" ", bx.w))
}

func (m *Model) fieldLabel(b *Buffer, f int, w int) string {
	st := style.Muted
	if m.editing(b) && m.field == f {
		st = style.AccentS
	}
	l := " " + fieldLabels[f] + " "
	return strings.Repeat(" ", max(w-len(l), 0)) + st.Render(l)
}

// renderBar returns the two bar lines.
func (m *Model) renderBar(b *Buffer, w int) []string {
	l := layoutBar(w)
	row0 := m.fieldLabel(b, fQuery, labelW) + m.renderField(b, fQuery, l[fQuery])
	row1 := m.fieldLabel(b, fProj, labelW) + m.renderField(b, fProj, l[fProj]) +
		m.fieldLabel(b, fSort, len(" Sort ")) + m.renderField(b, fSort, l[fSort]) +
		m.fieldLabel(b, fSkip, len(" Skip ")) + m.renderField(b, fSkip, l[fSkip]) +
		m.fieldLabel(b, fLimit, len(" Limit ")) + m.renderField(b, fLimit, l[fLimit])
	return []string{padTo(row0, w), padTo(row1, w)}
}

// barFieldAt maps a click in the bar (relative to the main area) to a field.
func barFieldAt(w, rx, row int) int {
	l := layoutBar(w)
	if row == 0 {
		return fQuery
	}
	for _, f := range []int{fProj, fSort, fSkip, fLimit} {
		if rx < l[f].x+l[f].w {
			return f
		}
	}
	return fLimit
}

var hlRe = regexp.MustCompile(`"(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?|\$[A-Za-z]+|\b(?:ObjectId|ISODate|Date|NumberLong|NumberInt|NumberDecimal|true|false|null)\b`)

// highlightQuery colours strings, $operators and helpers.
func highlightQuery(s string) string {
	return hlRe.ReplaceAllStringFunc(s, func(t string) string {
		switch t[0] {
		case '"', '\'':
			return lipglossFg(style.Green).Render(t)
		case '$':
			return style.AccentS.Render(t)
		}
		return lipglossFg(style.Cyan).Render(t)
	})
}

// compRect places the completion list under the word being completed.
func (m *Model) compRect() rect {
	b := m.editBuffer()
	if b == nil || !m.comp.open {
		return rect{}
	}
	mr := m.mainRect()
	bx := layoutBar(mr.w)[m.field]
	w := 20
	for _, it := range m.comp.items {
		w = max(w, ansi.StringWidth(it.label)+ansi.StringWidth(it.detail)+8)
	}
	w = min(w, 64)
	h := min(len(m.comp.items), maxCompRows) + 2
	x := mr.x + bx.x + 1 + min(ansi.StringWidth(string(m.input.Value[:m.comp.start])), max(bx.w-4, 0))
	x = max(0, min(x, m.width-w))
	return rect{x, mr.y + bx.y + 1, w, h}
}

func (m *Model) renderComp() (string, rect) {
	r := m.compRect()
	inner := r.w - 2
	var lines []string
	for i := 0; i < maxCompRows && m.comp.top+i < len(m.comp.items); i++ {
		idx := m.comp.top + i
		it := m.comp.items[idx]
		mark := map[byte]string{'f': "▪ ", 'o': "$ ", 'v': "= "}[it.kind]
		ms := map[byte]lipglossStyle{'f': lipglossFg(style.Cyan), 'o': style.AccentS, 'v': lipglossFg(style.Green)}[it.kind]
		if it.kind == 0 {
			mark, ms = "$ ", style.AccentS
			if !strings.HasPrefix(it.label, "$") {
				mark, ms = "ƒ ", lipglossFg(style.Green)
			}
		}
		ls, ds := style.Base, style.Dim
		if idx == m.comp.sel {
			ms, ls, ds = style.Cur(ms), style.Cur(ls).Bold(true), style.Cur(ds)
		}
		gap := max(inner-2-ansi.StringWidth(it.label)-ansi.StringWidth(it.detail), 1)
		line := ms.Render(mark) + ls.Render(it.label+strings.Repeat(" ", gap)) + ds.Render(it.detail)
		lines = append(lines, ansi.Truncate(line, inner, "…"))
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(style.Border).Width(r.w).Render(strings.Join(lines, "\n"))
	return box, r
}
