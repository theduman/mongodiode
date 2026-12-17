package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
)

// The Indexes view lists every index of the collection with all its options.
// It is plain text (searched by /) that styleIndexLine colors.

const (
	indexMark   = "⚡ "
	indexIndent = "   "
)

// indexOptionNames are the options with a friendlier name; any other option
// is shown under the server's own name.
var indexOptionNames = map[string]string{
	"sparse":                  "Sparse",
	"hidden":                  "Hidden",
	"partialFilterExpression": "Partial filter",
	"collation":               "Collation",
	"wildcardProjection":      "Wildcard fields",
	"weights":                 "Text weights",
	"clustered":               "Clustered",
}

// indexText is the text of the Indexes view, or why there is none.
func (m *Model) indexText(conn, db, coll string, w int) []string {
	if m.isView(conn, db, coll) {
		return []string{" " + termtext.Line(coll) + " is a view: views have no indexes"}
	}
	cm := m.meta[metaKey(conn, db, coll)]
	switch {
	case cm == nil:
		return []string{" " + loadingNote}
	case cm.indexErr != nil:
		return wrapLines([]string{" cannot list indexes: " + termtext.Line(cm.indexErr.Error())}, w)
	case len(cm.indexes) == 0:
		return []string{" (no indexes)"}
	}
	return wrapLines(indexLines(cm.indexes), w)
}

func indexLines(ixs []readonly.IndexInfo) []string {
	var lines []string
	for i, ix := range ixs {
		if i > 0 {
			lines = append(lines, "")
		}
		add := func(label, value string) {
			lines = append(lines, indexIndent+fmt.Sprintf("%-14s", termtext.Line(label))+"  "+termtext.Line(value))
		}
		lines = append(lines, indexMark+termtext.Line(ix.Name))
		var keys []string
		for _, k := range ix.Keys {
			keys = append(keys, k.Field+": "+k.Dir)
		}
		add("Keys", "{ "+strings.Join(keys, ", ")+" }")
		switch {
		case ix.Name == "_id_": // the server does not say so, but it always is
			add("Unique", "yes")
		default:
			add("Unique", yesNo(ix.Unique))
		}
		add("TTL", ttlText(ix))
		for _, o := range ix.Options {
			label := indexOptionNames[o.Key()]
			if label == "" {
				label = o.Key()
			}
			v := o.Value()
			if b, ok := v.BooleanOK(); ok {
				add(label, yesNo(b))
			} else {
				add(label, inlineShell(v))
			}
		}
	}
	return lines
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// ttlText says when a TTL index deletes documents.
func ttlText(ix readonly.IndexInfo) string {
	if ix.TTL == nil || len(ix.Keys) == 0 {
		return "no"
	}
	when := humanSeconds(*ix.TTL) + " after " + ix.Keys[0].Field
	if *ix.TTL == 0 {
		when = "at the time in " + ix.Keys[0].Field
	}
	return fmt.Sprintf("documents are deleted %s (expireAfterSeconds: %d)", when, *ix.TTL)
}

// humanSeconds is exact: it uses the largest unit that divides s.
func humanSeconds(s int64) string {
	n, unit := s, "second"
	switch {
	case s%86400 == 0:
		n, unit = s/86400, "day"
	case s%3600 == 0:
		n, unit = s/3600, "hour"
	case s%60 == 0:
		n, unit = s/60, "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// inlineShell renders a value in shell syntax on one line.
func inlineShell(v bson.RawValue) string {
	var parts []string
	switch v.Type {
	case bson.TypeEmbeddedDocument:
		elems, _ := v.Document().Elements()
		for _, e := range elems {
			parts = append(parts, filter.Key(e.Key())+": "+inlineShell(e.Value()))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case bson.TypeArray:
		vals, _ := v.Array().Values()
		for _, e := range vals {
			parts = append(parts, inlineShell(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return bsonfmt.ShellValue(v)
}

// styleIndexLine colors one line of indexLines.
func styleIndexLine(l string) string {
	if strings.HasPrefix(l, indexMark) {
		return lipglossFg(style.Yellow).Render(l)
	}
	text, ok := strings.CutPrefix(l, indexIndent)
	if !ok || strings.HasPrefix(text, " ") { // a message or a wrapped line
		return style.Base.Render(l)
	}
	label, value, _ := strings.Cut(text, "  ")
	vs := style.Base
	if strings.TrimSpace(value) == "no" {
		vs = style.Dim
	}
	return style.Muted.Render(indexIndent+label) + vs.Render("  "+value)
}

func (m *Model) bufIndexText(b *Buffer) []string {
	return m.indexText(b.Conn, b.DB, b.Coll, m.mainRect().w)
}

func (m *Model) renderIndexes(b *Buffer, h int) []string {
	lines := m.bufIndexText(b)
	b.ixTop = max(0, min(b.ixTop, len(lines)-h))
	re := m.searchRe()
	var out []string
	for i := b.ixTop; i < min(b.ixTop+h, len(lines)); i++ {
		if re != nil && re.MatchString(lines[i]) {
			out = append(out, markHits(lines[i], re, i == b.ixHit-1))
		} else {
			out = append(out, styleIndexLine(lines[i]))
		}
	}
	return out
}

func (m *Model) indexAction(b *Buffer, action string, n int) {
	h := m.contentHeight()
	last := max(len(m.bufIndexText(b))-h, 0)
	switch action {
	case "index.down":
		b.ixTop += n
	case "index.up":
		b.ixTop -= n
	case "index.halfdown":
		b.ixTop += max(h/2, 1) * n
	case "index.halfup":
		b.ixTop -= max(h/2, 1) * n
	case "index.top":
		b.ixTop = 0
	case "index.bottom":
		b.ixTop = last
	}
	b.ixTop = max(0, min(b.ixTop, last))
	b.ixHit = 0 // n continues from the view, not from the last match
}

// jumpIndexes moves to the next line with a match, scrolling it into view.
func (m *Model) jumpIndexes(b *Buffer, dir int) tea.Cmd {
	re := m.searchRe()
	lines := m.bufIndexText(b)
	n, h := len(lines), m.contentHeight()
	if re == nil {
		return nil
	}
	cur := b.ixHit - 1
	if cur < 0 {
		cur = b.ixTop
		if dir > 0 {
			cur-- // the first visible line counts too
		}
	}
	for i := 1; i <= n; i++ {
		idx := ((cur+dir*i)%n + n) % n
		if !re.MatchString(lines[idx]) {
			continue
		}
		b.ixHit = idx + 1
		if idx < b.ixTop || idx >= b.ixTop+h {
			b.ixTop = max(0, min(idx-h/3, n-h))
		}
		return nil
	}
	return m.setMsg("not found: "+m.search, true)
}

// openIndexesFor shows the same text in a popup, for a collection that may
// not be open (the sidebar's index nodes).
func (m *Model) openIndexesFor(conn, db, coll string) {
	lines := m.indexText(conn, db, coll, min(96, m.width-4)-4) // the popup's inner width, as in openHelp
	for i, l := range lines {
		lines[i] = styleIndexLine(l)
	}
	m.popup = &textPopup{title: "Indexes — " + termtext.Line(db+"."+coll), lines: lines}
}
