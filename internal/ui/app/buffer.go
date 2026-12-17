package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/tuikit/grid"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
)

type viewMode int

// The order is the switcher's order (and Tab's).
const (
	viewJSON viewMode = iota
	viewTable
	viewTree
	viewIndexes
	viewCount // number of views
)

func (v viewMode) String() string { return [...]string{"JSON", "Table", "Tree", "Indexes"}[v] }

const DefaultLimit = 50

// pageMove says which page a load fetches.
type pageMove int

const (
	moveFirst pageMove = iota
	moveNext
	movePrev
	moveLast
	moveReload
)

type Buffer struct {
	ID   int
	Conn string
	DB   string
	Coll string
	Dup  int

	View viewMode
	// the query bar, as typed (mongo shell syntax); "" = not set
	Query string
	Proj  string
	Sort  string
	Skip  int
	Limit int
	// parsed from Sort / Proj when applied
	SortKeys []filter.SortKey // empty = _id ascending
	proj     filter.Projection

	Docs []bson.Raw
	// paging: by _id keyset in the default order, otherwise by skip
	pageCond     bson.D // keyset condition that produced the current page (for reload)
	pageReversed bool
	Offset       int64 // index of the first doc on this page
	OffsetKnown  bool
	AtStart      bool
	AtEnd        bool
	Total        int64 // -1 unknown
	Exact        bool

	// table view
	Columns        []string
	Cols           []grid.Column
	Rows           [][]grid.Cell
	CurRow, CurCol int
	Top, Left      int

	// tree view
	treeCursor int
	treeTop    int
	expanded   map[string]bool

	// json view: the cursor is line jsonScroll of document CurRow; jsonView
	// is the first visible line of the page
	jsonScroll int
	jsonView   int
	jsonSnap   bool // show the cursor's document from the top (jsonToDoc)
	jsonLeft   int
	jsonFor    []bson.Raw // page the cached lines belong to
	jsonLines  []string
	jsonRefs   []bsonfmt.LineRef // the field on each line
	jsonStarts []int
	jsonHit    int // 1 + line of the current search match; 0 = none

	// indexes view
	ixTop int // first visible line
	ixHit int // 1 + line of the current search match; 0 = none

	Loading   bool
	Err       error
	Seq       int
	Elapsed   time.Duration
	busySince time.Time // when the running load or count started (zero: none)

	// cancel funcs of the running page load / exact count (nil = none)
	loadCancel, countCancel context.CancelFunc
	loadMove                pageMove
}

var errCancelled = errors.New("query cancelled — r: run it again")

// newLoadCtx returns the context for a new page load; a load that is still
// running is cancelled (its result would be dropped anyway).
func (b *Buffer) newLoadCtx(move pageMove) context.Context {
	if b.loadCancel != nil {
		b.loadCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.loadCancel, b.loadMove = cancel, move
	return ctx
}

func (b *Buffer) newCountCtx() context.Context {
	if b.countCancel != nil {
		b.countCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.countCancel = cancel
	return ctx
}

// running reports whether a page load or count of b is in flight.
func (b *Buffer) running() bool { return b.loadCancel != nil || b.countCancel != nil }

// busy reports whether b waits for anything.
func (b *Buffer) busy() bool { return b.Loading || b.running() }

// cancelQueries stops b's running queries (the server kills an operation
// whose client goes away) and drops their late results. Paging only changes
// state when a page arrives, so a cancelled page move keeps the current
// page; a cancelled first page (new query/sort) leaves the grid empty with
// errCancelled, and r runs it again.
func (b *Buffer) cancelQueries() {
	if b.loadCancel != nil {
		b.loadCancel()
		b.loadCancel = nil
		b.Loading = false
		if b.loadMove == moveFirst || len(b.Docs) == 0 {
			b.Docs, b.Rows = nil, nil
			b.pageCond, b.pageReversed = nil, false
			b.Err, b.Elapsed = errCancelled, 0
		}
	}
	if b.countCancel != nil {
		b.countCancel()
		b.countCancel = nil
	}
	b.Seq++
}

func (b *Buffer) Title() string {
	t := b.Coll
	if b.Dup > 1 {
		t += fmt.Sprintf(" (%d)", b.Dup)
	}
	return termtext.Line(t)
}

func (b *Buffer) FullName() string { return b.DB + "." + b.Coll }

// pagingKeys is the sort with the _id tie breaker appended.
func (b *Buffer) pagingKeys() []filter.SortKey { return filter.PagingKeys(b.SortKeys) }

// keyset reports whether pages continue from the last _id. That is only
// exact in _id order (an _id is never an array) and needs the _id in the
// documents; any other order pages with skip.
func (b *Buffer) keyset() bool {
	return !b.proj.HideID && (len(b.SortKeys) == 0 || len(b.SortKeys) == 1 && b.SortKeys[0].Field == "_id")
}

func (b *Buffer) limit() int {
	if b.Limit <= 0 {
		return DefaultLimit
	}
	return b.Limit
}

// sortDoc returns the sort specification; reversed flips every direction.
func (b *Buffer) sortDoc(reversed bool) bson.D {
	var d bson.D
	for _, k := range b.pagingKeys() {
		dir := 1
		if k.Desc != reversed {
			dir = -1
		}
		d = append(d, bson.E{Key: k.Field, Value: dir})
	}
	return d
}

func humanCount(n int64) string {
	switch {
	case n < 10_000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return fmt.Sprintf("%.1fK", float64(n)/1000)
	case n < 1_000_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
}

func (b *Buffer) totalText() string {
	switch {
	case b.Exact:
		return fmt.Sprint(b.Total)
	case b.Total >= 0:
		return "~" + humanCount(b.Total)
	}
	return "?"
}

// rangeText renders "1–50 of 12,402" (or "… – 3.2M" after jumping to the end).
func (b *Buffer) rangeText() string {
	if len(b.Docs) == 0 {
		if b.Loading {
			return "loading…"
		}
		return "0 documents"
	}
	if !b.OffsetKnown {
		// reached from the end: the absolute position is unknown until gC
		if b.AtEnd {
			return fmt.Sprintf("last %d of %s", len(b.Docs), b.totalText())
		}
		return fmt.Sprintf("%d (from the end) of %s", len(b.Docs), b.totalText())
	}
	return fmt.Sprintf("%d–%d of %s", b.Offset+1, b.Offset+int64(len(b.Docs)), b.totalText())
}

func (b *Buffer) curDoc() (bson.Raw, bool) {
	if b.CurRow < 0 || b.CurRow >= len(b.Docs) {
		return nil, false
	}
	return b.Docs[b.CurRow], true
}

// cellValue returns the value under the table cursor.
func (b *Buffer) cellValue() (bson.RawValue, string, bool) {
	doc, ok := b.curDoc()
	if !ok || b.CurCol < 0 || b.CurCol >= len(b.Columns) {
		return bson.RawValue{}, "", false
	}
	f := b.Columns[b.CurCol]
	v, has := bsonfmt.Lookup(doc, f)
	return v, f, has
}

// typeBadge marks types that would be ambiguous as plain text.
func typeBadge(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeDecimal128:
		return "dec"
	case bson.TypeInt64:
		return "long"
	case bson.TypeBinary:
		if st, _ := v.Binary(); st == 4 || st == 3 {
			return "uuid"
		}
		return "bin"
	case bson.TypeTimestamp:
		return "ts"
	}
	return ""
}

// buildTable derives the columns: the projected fields for an inclusion
// projection, otherwise the sampled schema's top-level fields (so columns
// stay stable across pages and the sort field never disappears) plus any
// extra keys found on this page, ordered _id first and then by frequency.
func (b *Buffer) buildTable(schemaTop []string) {
	var cols []string
	if len(b.proj.Include) > 0 {
		if !b.proj.HideID {
			cols = append(cols, "_id")
		}
		for _, e := range b.proj.Doc {
			if e.Key != "_id" {
				cols = append(cols, e.Key)
			}
		}
	} else {
		count := map[string]int{}
		var order []string
		for _, d := range b.Docs {
			elems, _ := d.Elements()
			for _, e := range elems {
				k := e.Key()
				if count[k] == 0 {
					order = append(order, k)
				}
				count[k]++
			}
		}
		stableSort(order, func(a, c string) bool {
			if a == "_id" || c == "_id" {
				return a == "_id"
			}
			return count[a] > count[c]
		})
		if len(schemaTop) > 0 {
			cols = append(cols, schemaTop...)
			seen := map[string]bool{}
			for _, c := range cols {
				seen[c] = true
			}
			for _, c := range order {
				if !seen[c] {
					cols = append(cols, c)
				}
			}
		} else {
			cols = order
		}
		if len(b.proj.Exclude) > 0 || b.proj.HideID {
			kept := cols[:0]
			for _, c := range cols {
				if !b.proj.Exclude[c] && !(c == "_id" && b.proj.HideID) {
					kept = append(kept, c)
				}
			}
			cols = kept
		}
	}
	b.Columns = cols
	b.Cols = make([]grid.Column, len(cols))
	for i, c := range cols {
		col := grid.Column{Title: termtext.Line(c)}
		keys := b.SortKeys
		if len(keys) == 0 {
			keys = b.pagingKeys()
		}
		for n, k := range keys {
			if k.Field != c {
				continue
			}
			col.Marker = "▲"
			if k.Desc {
				col.Marker = "▼"
			}
			if len(keys) > 1 {
				col.Marker += fmt.Sprint(n + 1)
			}
		}
		b.Cols[i] = col
	}
	numeric := make([]int, len(cols))
	b.Rows = make([][]grid.Cell, len(b.Docs))
	for r, d := range b.Docs {
		row := make([]grid.Cell, len(cols))
		for i, c := range cols {
			v, ok := bsonfmt.Lookup(d, c)
			switch {
			case !ok:
				row[i] = grid.Cell{Text: "—", Dim: true}
			case v.Type == bson.TypeNull:
				row[i] = grid.Cell{Text: "null", Dim: true}
			default:
				row[i] = grid.Cell{Text: bsonfmt.Cell(v), Suffix: typeBadge(v)}
				switch v.Type {
				case bson.TypeInt32, bson.TypeInt64, bson.TypeDouble, bson.TypeDecimal128:
					numeric[i]++
				}
			}
		}
		b.Rows[r] = row
	}
	for i := range b.Cols {
		b.Cols[i].Right = len(b.Docs) > 0 && numeric[i]*2 > len(b.Docs)
	}
	grid.ComputeWidths(b.Cols, b.Rows)
}

func stableSort(s []string, less func(a, b string) bool) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(s[j], s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// findQuery builds the query for a page move and returns the keyset
// condition used, so the page can be reloaded later. With skip paging the
// page starts at q.Skip; the last page needs the total, so its Skip is set
// by the caller.
func (b *Buffer) findQuery(move pageMove, userFilter bson.D) (readonly.FindQuery, bson.D, bool) {
	q := readonly.FindQuery{Limit: int64(b.limit()), Projection: b.proj.Doc, Filter: userFilter}
	if !b.keyset() {
		q.Sort = b.sortDoc(false)
		switch q.Skip = int64(b.Skip); move {
		case moveNext:
			q.Skip = b.Offset + int64(len(b.Docs))
		case movePrev:
			// the documents right before this page, without overlapping it
			q.Skip = max(b.Offset-int64(b.limit()), int64(b.Skip))
			q.Limit = max(b.Offset-q.Skip, 1)
		case moveReload:
			q.Skip = b.Offset
		}
		return q, nil, false
	}
	desc := len(b.SortKeys) == 1 && b.SortKeys[0].Desc
	reversed := false
	var cond bson.D
	switch move {
	case moveFirst:
	case moveLast:
		reversed = true
	case moveReload:
		cond, reversed = b.pageCond, b.pageReversed
	case moveNext:
		if len(b.Docs) > 0 {
			cond = filter.AfterID(b.Docs[len(b.Docs)-1].Lookup("_id"), !desc)
		}
	case movePrev:
		if len(b.Docs) > 0 {
			cond = filter.AfterID(b.Docs[0].Lookup("_id"), desc)
			reversed = true
		}
	}
	if cond == nil && !reversed {
		q.Skip = int64(b.Skip) // skip only places the first page; later pages continue by key
	}
	q.Filter = filter.And(userFilter, cond)
	q.Sort = b.sortDoc(reversed)
	return q, cond, reversed
}
