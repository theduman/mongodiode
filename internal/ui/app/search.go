package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/tuikit/style"
)

// Search (/, n, N) works on the current page in every view: table cells,
// JSON lines, tree nodes (collapsed ones too; a match is opened) and index
// details.

// searchRe matches the search term, ignoring case; nil when there is none.
func (m *Model) searchRe() *regexp.Regexp {
	term := m.searchTerm()
	if term == "" {
		return nil
	}
	return regexp.MustCompile("(?i)" + regexp.QuoteMeta(term))
}

// searchTerm is the term to highlight: while / is being typed, the typed
// text (so matches light up as you type, like Neovim's incsearch);
// otherwise the last search.
func (m *Model) searchTerm() string {
	if m.mode == modeSearch {
		return m.input.String()
	}
	return m.search
}

// searchNext jumps to the next (dir 1) or previous (dir -1) match.
func (m *Model) searchNext(b *Buffer, dir int) tea.Cmd {
	switch b.View {
	case viewJSON:
		return m.jumpJSON(b, dir)
	case viewTree:
		return m.jumpTree(b, dir)
	case viewIndexes:
		return m.jumpIndexes(b, dir)
	}
	return m.jumpSearch(b, dir)
}

// searchCount returns the position of the current match and the number of
// matches on the page, like Neovim's [3/12]. cur counts the matches up to the
// cursor, so it is 0 before the first one.
func (m *Model) searchCount(b *Buffer) (cur, total int) {
	re := m.searchRe()
	if re == nil {
		return 0, 0
	}
	switch b.View {
	case viewJSON:
		lines, _ := b.jsonPage()
		at := b.jsonHit - 1
		if at < 0 {
			at = b.jsonCursor()
		}
		for i, l := range lines {
			if re.MatchString(l) {
				total++
				if i <= at {
					cur++
				}
			}
		}
	case viewTree:
		at := b.treeOrderIndex()
		for i, n := range b.treeSearchOrder() {
			if k, v := treeNodeHit(re, n); k || v {
				total++
				if i <= at {
					cur++
				}
			}
		}
	case viewIndexes:
		at := b.ixHit - 1
		if at < 0 {
			at = b.ixTop - 1
		}
		for i, l := range m.bufIndexText(b) {
			if re.MatchString(l) {
				total++
				if i <= at {
					cur++
				}
			}
		}
	default:
		hit := m.searchHit(b)
		cols := len(b.Cols)
		for r := range b.Rows {
			for c := range cols {
				if hit(r, c) {
					total++
					if r < b.CurRow || r == b.CurRow && c <= b.CurCol {
						cur++
					}
				}
			}
		}
	}
	return cur, total
}

func searchCountText(cur, total int) string { return fmt.Sprintf("[%d/%d]", cur, total) }

// markHits renders line with every match highlighted: yellow, or in the
// cursor colour on the current match's line (like the grid's current cell).
func markHits(line string, re *regexp.Regexp, current bool) string {
	hit := style.SearchHit
	if current {
		hit = style.Cursor
	}
	var sb strings.Builder
	last := 0
	for _, loc := range re.FindAllStringIndex(line, -1) {
		sb.WriteString(style.Base.Render(line[last:loc[0]]))
		sb.WriteString(hit.Render(line[loc[0]:loc[1]]))
		last = loc[1]
	}
	sb.WriteString(style.Base.Render(line[last:]))
	return sb.String()
}

// ---------------------------------------------------------------- JSON

// jumpJSON moves to the next line with a match, scrolling it into view.
func (m *Model) jumpJSON(b *Buffer, dir int) tea.Cmd {
	re := m.searchRe()
	lines, _ := b.jsonPage()
	if re == nil || len(lines) == 0 {
		return nil
	}
	h := max(m.contentHeight()-1, 1)
	top := b.jsonTop(h)
	cur := b.jsonHit - 1
	if cur < 0 {
		cur = b.jsonCursor()
		if dir > 0 {
			cur-- // the cursor's line counts too
		}
	}
	n := len(lines)
	for i := 1; i <= n; i++ {
		idx := ((cur+dir*i)%n + n) % n
		loc := re.FindStringIndex(lines[idx])
		if loc == nil {
			continue
		}
		b.jsonHit = idx + 1
		b.setJSONCursor(idx)
		if idx < top || idx >= top+h {
			b.jsonView = max(idx-h/3, 0)
		}
		avail := m.mainRect().w - len(fmt.Sprint(len(b.Docs))) - 2
		col := ansi.StringWidth(lines[idx][:loc[0]])
		end := col + ansi.StringWidth(lines[idx][loc[0]:loc[1]])
		if col < b.jsonLeft || end > b.jsonLeft+avail {
			b.jsonLeft = max(0, col-avail/3)
		}
		return nil
	}
	return m.setMsg("not found on this page: "+m.search, true)
}

// ---------------------------------------------------------------- tree

// treeSearchOrder lists every node of the page as if all were expanded.
func (b *Buffer) treeSearchOrder() []tnode {
	var out []tnode
	for i, d := range b.Docs {
		out = append(out, tnode{doc: i, container: true})
		out = walkTree(out, i, "", d, false)
	}
	return out
}

func walkTree(out []tnode, doc int, prefix string, raw bson.Raw, array bool) []tnode {
	elems, err := raw.Elements()
	if err != nil {
		return out
	}
	for _, e := range elems {
		key, path := e.Key(), e.Key()
		if prefix != "" {
			path = prefix + "." + key
		}
		if array {
			key = "[" + key + "]"
		}
		v := e.Value()
		n := tnode{doc: doc, path: path, key: key, v: v}
		out = append(out, n)
		switch v.Type {
		case bson.TypeEmbeddedDocument:
			out = walkTree(out, doc, path, v.Document(), false)
		case bson.TypeArray:
			out = walkTree(out, doc, path, bson.Raw(v.Array()), true)
		}
	}
	return out
}

// treeNodeHit tells whether a field's name or its (non-container) value
// matches. Document roots and array indexes are not searched.
func treeNodeHit(re *regexp.Regexp, n tnode) (key, val bool) {
	if n.path == "" {
		return false, false
	}
	key = !strings.HasPrefix(n.key, "[") && re.MatchString(n.key)
	isContainer := n.v.Type == bson.TypeEmbeddedDocument || n.v.Type == bson.TypeArray
	val = !isContainer && re.MatchString(bsonfmt.Cell(n.v))
	return key, val
}

// treeOrderIndex is the cursor node's index in treeSearchOrder.
func (b *Buffer) treeOrderIndex() int {
	nodes := b.treeNodes()
	if b.treeCursor < 0 || b.treeCursor >= len(nodes) {
		return -1
	}
	c := nodes[b.treeCursor]
	for i, n := range b.treeSearchOrder() {
		if n.doc == c.doc && n.path == c.path {
			return i
		}
	}
	return -1
}

// jumpTree moves to the next matching node, opening its parents.
func (m *Model) jumpTree(b *Buffer, dir int) tea.Cmd {
	re := m.searchRe()
	all := b.treeSearchOrder()
	if re == nil || len(all) == 0 {
		return nil
	}
	cur, n := b.treeOrderIndex(), len(all)
	if cur < 0 {
		cur = -1
	}
	for i := 1; i <= n; i++ {
		idx := ((cur+dir*i)%n + n) % n
		hit := all[idx]
		if k, v := treeNodeHit(re, hit); !k && !v {
			continue
		}
		doc := strconv.Itoa(hit.doc) + "/"
		b.expanded[doc] = true
		parts := strings.Split(hit.path, ".")
		for j := 1; j < len(parts); j++ {
			b.expanded[doc+strings.Join(parts[:j], ".")] = true
		}
		for j, nd := range b.treeNodes() {
			if nd.doc == hit.doc && nd.path == hit.path {
				b.treeCursor = j
				break
			}
		}
		b.CurRow = hit.doc
		return nil
	}
	return m.setMsg("not found on this page: "+m.search, true)
}
