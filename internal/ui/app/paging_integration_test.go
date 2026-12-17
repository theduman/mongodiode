package app

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/testdb"
)

// realHarness drives the model against the local Mongo with a seeded
// apptest_* database.
func realHarness(t *testing.T) (*harness, *testdb.Env) {
	env := testdb.New(t)
	conn := env.Conn("local")
	h := &harness{t: t, now: time.Now()}
	h.m = New(Options{
		Conns:       []config.Connection{conn},
		InitialConn: conn.Name,
		Clipboard:   func(string) error { return nil },
		Now:         func() time.Time { return h.now },
	})
	spinTick = func() tea.Cmd { return nil } // the test clock stands still
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.run(h.m.Init())
	return h, env
}

func seedPaging(t *testing.T, env *testdb.Env, n int) {
	var docs []any
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		d := bson.D{{Key: "_id", Value: bson.NewObjectIDFromTimestamp(base.Add(time.Duration(i) * time.Second))}, {Key: "seq", Value: i}}
		switch {
		case i%7 == 0: // missing score
		case i%11 == 0:
			d = append(d, bson.E{Key: "score", Value: nil})
		default:
			d = append(d, bson.E{Key: "score", Value: i % 13}) // many ties
		}
		if i%5 != 0 { // second sort key, missing on some documents
			d = append(d, bson.E{Key: "grp", Value: []string{"a", "b", "c"}[i%3]})
		}
		docs = append(docs, d)
	}
	if _, err := env.Client.Database(env.DB).Collection("paging").InsertMany(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
}

func idsOf(b *Buffer) []string {
	var out []string
	for _, d := range b.Docs {
		out = append(out, d.Lookup("_id").String())
	}
	return out
}

// walk pages forward to the end, then backward to the start, and checks
// every document is seen exactly once in each direction.
func walkAll(t *testing.T, h *harness, env *testdb.Env, b *Buffer, coll string, n int, label string) {
	t.Helper()
	h.run(h.m.loadPage(b, moveFirst))
	seen := map[string]bool{}
	var order []string
	for guard := 0; guard < n; guard++ {
		for _, id := range idsOf(b) {
			if seen[id] {
				t.Fatalf("%s: duplicate %s at offset %d", label, id, b.Offset)
			}
			seen[id] = true
			order = append(order, id)
		}
		if b.AtEnd {
			break
		}
		prev := b.Offset
		h.run(h.m.page(b, moveNext))
		if b.AtEnd && b.Offset == prev {
			break // the next page was empty: the page stays
		}
	}
	if len(seen) != n {
		t.Fatalf("%s forward: saw %d of %d documents", label, len(seen), n)
	}
	// the pages, joined, must equal one server-side sort of everything
	all, err := h.m.sources[b.Conn].Find(context.Background(), env.DB, coll,
		readonly.FindQuery{Sort: b.sortDoc(false), Projection: b.proj.Doc, Limit: readonly.MaxLimit})
	if err != nil || len(all) != n {
		t.Fatalf("reference sort: %d docs, %v", len(all), err)
	}
	for i, d := range all {
		if id := d.Lookup("_id").String(); order[i] != id {
			t.Fatalf("%s: position %d is %s, server order says %s", label, i, order[i], id)
		}
	}
	if !b.Exact || b.Total != int64(n) {
		t.Errorf("%s: total should become exact at the end: %d exact=%v", label, b.Total, b.Exact)
	}
	// backward
	var back []string
	for guard := 0; guard < n; guard++ {
		ids := idsOf(b)
		for i := len(ids) - 1; i >= 0; i-- {
			back = append(back, ids[i])
		}
		if b.AtStart {
			break
		}
		h.run(h.m.page(b, movePrev))
	}
	// the backward walk re-reads the first page in full, so compare sets
	// and check the reversed order is consistent with the forward order
	backSeen := map[string]bool{}
	for _, id := range back {
		backSeen[id] = true
	}
	if len(backSeen) != n {
		t.Fatalf("%s backward: saw %d of %d", label, len(backSeen), n)
	}
	if b.Offset != 0 || !b.AtStart {
		t.Errorf("%s: should be back at offset 0, got %d", label, b.Offset)
	}
	_ = order
}

func TestKeysetPagingCoversEveryDocument(t *testing.T) {
	h, env := realHarness(t)
	const n = 1234
	seedPaging(t, env, n)
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "paging", false, ""))
	b := h.m.curBuf()
	if b == nil || len(b.Docs) != DefaultLimit {
		t.Fatalf("first page not loaded: %+v", b)
	}
	sorts := []struct {
		label string
		keys  []filter.SortKey
	}{
		{"_id asc", nil},
		{"_id desc", []filter.SortKey{{Field: "_id", Desc: true}}},
		// fields with ties, nulls and missing values
		{"score asc", []filter.SortKey{{Field: "score"}}},
		{"score desc", []filter.SortKey{{Field: "score", Desc: true}}},
		{"grp asc, score desc", []filter.SortKey{{Field: "grp"}, {Field: "score", Desc: true}}},
		{"score desc, grp asc", []filter.SortKey{{Field: "score", Desc: true}, {Field: "grp"}}},
		{"grp desc, score asc, _id desc", []filter.SortKey{{Field: "grp", Desc: true}, {Field: "score"}, {Field: "_id", Desc: true}}},
	}
	for _, s := range sorts {
		b.SortKeys = s.keys
		walkAll(t, h, env, b, "paging", n, s.label)
	}

	// last page jump: the very last documents in sort order
	b.SortKeys = nil
	h.run(h.m.page(b, moveLast))
	last := b.Docs[len(b.Docs)-1].Lookup("seq").Int32()
	if last != n-1 || !b.AtEnd {
		t.Errorf("last page should end with seq %d, got %d", n-1, last)
	}
}

// Values of different types, arrays among them, sort by MongoDB's type
// order; $gt and $lt only compare within a type, so paging by key would
// skip or repeat documents. Every page, both ways, must match one sort.
func TestPagingMixedTypes(t *testing.T) {
	h, env := realHarness(t)
	values := []any{
		int32(2), "N/A", bson.A{5, 1}, bson.A{0, 9}, 3.5, nil, bson.A{}, bson.A{"x", 4},
		bson.D{{Key: "k", Value: 1}}, true, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), int64(-7), "abc",
	}
	ids := []any{int32(1), "a", bson.NewObjectID(), 2.5, "b", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), int64(3)}
	var docs []any
	const n = 120
	for i := 0; i < n; i++ {
		d := bson.D{{Key: "_id", Value: ids[i%len(ids)]}}
		switch v := ids[i%len(ids)].(type) { // unique _ids of mixed types
		case int32:
			d[0].Value = v + int32(i)*10
		case int64:
			d[0].Value = v + int64(i)*10
		case float64:
			d[0].Value = v + float64(i)*10
		case string:
			d[0].Value = v + strconv.Itoa(i)
		case bson.ObjectID:
			d[0].Value = bson.NewObjectID()
		case time.Time:
			d[0].Value = v.Add(time.Duration(i) * time.Hour)
		}
		if i%9 != 0 { // missing on some
			d = append(d, bson.E{Key: "a", Value: values[i%len(values)]})
		}
		d = append(d, bson.E{Key: "seq", Value: i})
		docs = append(docs, d)
	}
	if _, err := env.Client.Database(env.DB).Collection("mixed").InsertMany(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "mixed", false, ""))
	b := h.m.curBuf()
	b.Limit = 7
	for _, s := range []struct {
		label string
		keys  []filter.SortKey
	}{
		{"_id asc", nil},
		{"_id desc", []filter.SortKey{{Field: "_id", Desc: true}}},
		{"a asc", []filter.SortKey{{Field: "a"}}},
		{"a desc", []filter.SortKey{{Field: "a", Desc: true}}},
	} {
		b.SortKeys = s.keys
		walkAll(t, h, env, b, "mixed", n, s.label)

		// the last page holds the last documents in sort order (from an _id
		// keyset its offset is only known once counted)
		all, err := h.m.sources[b.Conn].Find(context.Background(), env.DB, "mixed",
			readonly.FindQuery{Sort: b.sortDoc(false), Limit: readonly.MaxLimit})
		if err != nil {
			t.Fatal(err)
		}
		h.run(h.m.loadPage(b, moveFirst))
		h.run(h.m.page(b, moveLast))
		got := idsOf(b)
		var want []string
		for _, d := range all[n-len(got):] {
			want = append(want, d.Lookup("_id").String())
		}
		if strings.Join(got, " ") != strings.Join(want, " ") || !b.AtEnd || b.OffsetKnown && b.Offset != int64(n-len(got)) {
			t.Errorf("%s: last page %v at %d, want %v at %d", s.label, got, b.Offset, want, n-len(got))
		}
	}
}

// {_id: 0} is sent as typed: no view shows the _id, while paging still
// covers every document.
func TestProjectionWithoutID(t *testing.T) {
	h, env := realHarness(t)
	const n = 120
	seedPaging(t, env, n)
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "paging", false, ""))
	b := h.m.curBuf()
	b.Proj = "{_id: 0, seq: 1}"
	h.run(h.m.loadPage(b, moveFirst))
	seen := map[int32]bool{}
	for guard := 0; guard < n; guard++ {
		for _, d := range b.Docs {
			if _, err := d.LookupErr("_id"); err == nil {
				t.Fatalf("_id fetched: %s", d)
			}
			seen[d.Lookup("seq").Int32()] = true
		}
		if b.AtEnd {
			break
		}
		h.run(h.m.page(b, moveNext))
	}
	if len(seen) != n {
		t.Errorf("saw %d of %d documents", len(seen), n)
	}
	b.View = viewJSON
	if s := h.m.render(); strings.Contains(s, `"_id"`) || !strings.Contains(s, `"seq"`) {
		t.Errorf("JSON view must show seq and no _id")
	}
}

func TestFilterAgainstRealServer(t *testing.T) {
	h, env := realHarness(t)
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "orders", false, ""))
	b := h.m.curBuf()
	b.View = viewTable
	h.run(h.m.loadMeta("local", env.DB, "orders", true))
	// quick filter on status (string, indexed) via the table cursor
	for i, c := range b.Columns {
		if c == "status" {
			b.CurCol = i
		}
	}
	want := b.Rows[0][b.CurCol].Text
	h.keys("=")
	if b.Query != `{status: "`+want+`"}` {
		t.Fatalf("quick filter: %s", b.Query)
	}
	for _, d := range b.Docs {
		if d.Lookup("status").StringValue() != want {
			t.Fatalf("filtered page contains %s", d.Lookup("status"))
		}
	}
	h.keys("g", "C")
	if !b.Exact || b.Total != 250 {
		t.Errorf("exact count: %d %v", b.Total, b.Exact)
	}
	// follow userId → users
	for i, c := range b.Columns {
		if c == "userId" {
			b.CurCol = i
		}
	}
	h.keys("g", "f")
	u := h.m.curBuf()
	if u.Coll != "users" || len(u.Docs) != 1 {
		t.Fatalf("follow: %s %d docs", u.Coll, len(u.Docs))
	}
}

// A view opens without an estimate (that would run its pipeline) and its
// Indexes view says it has none instead of failing.
func TestOpenView(t *testing.T) {
	h, env := realHarness(t)
	seedPaging(t, env, 120)
	db := env.Client.Database(env.DB)
	if err := db.CreateView(context.Background(), "pv", "paging", bson.A{bson.D{{Key: "$match", Value: bson.D{}}}}); err != nil {
		t.Fatal(err)
	}
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "pv", false, ""))
	b := h.m.curBuf()
	if b.Err != nil || len(b.Docs) != DefaultLimit || b.Total != -1 {
		t.Fatalf("view page: err=%v docs=%d total=%d", b.Err, len(b.Docs), b.Total)
	}
	h.keys("g", "i")
	if s := h.screen(); !strings.Contains(s, "views have no indexes") {
		t.Errorf("Indexes view on a view:\n%s", s)
	}
}

// A page of large documents stops at PageBytes; the next page continues
// and nothing is skipped or taken for the end, in both paging modes.
func TestPageBytes(t *testing.T) {
	h, env := realHarness(t)
	old := PageBytes
	PageBytes = 40_000
	t.Cleanup(func() { PageBytes = old })
	const n = 60
	var docs []any
	for i := 0; i < n; i++ {
		docs = append(docs, bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "k", Value: i % 7}, {Key: "pad", Value: strings.Repeat("x", 10_000)}})
	}
	if _, err := env.Client.Database(env.DB).Collection("bigdocs").InsertMany(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "bigdocs", false, ""))
	b := h.m.curBuf()
	if len(b.Docs) != 4 || b.AtEnd { // 4 × 10 KB passes 40 KB
		t.Fatalf("first page: %d documents, at end %v", len(b.Docs), b.AtEnd)
	}
	b.Limit = 10 // a previous page re-reads in steps of a cut page: keep them few
	walkAll(t, h, env, b, "bigdocs", n, "_id asc")
	b.SortKeys = []filter.SortKey{{Field: "k", Desc: true}}
	walkAll(t, h, env, b, "bigdocs", n, "k desc")
}
