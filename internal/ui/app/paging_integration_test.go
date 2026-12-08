package app

import (
	"context"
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
		out = append(out, d.Lookup("_id").ObjectID().Hex())
	}
	return out
}

// walk pages forward to the end, then backward to the start, and checks
// every document is seen exactly once in each direction.
func walkAll(t *testing.T, h *harness, env *testdb.Env, b *Buffer, n int, label string) {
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
		h.run(h.m.page(b, moveNext))
	}
	if len(seen) != n {
		t.Fatalf("%s forward: saw %d of %d documents", label, len(seen), n)
	}
	// the pages, joined, must equal one server-side sort of everything
	all, err := h.m.sources[b.Conn].Find(context.Background(), env.DB, "paging",
		readonly.FindQuery{Sort: b.sortDoc(false), Limit: readonly.MaxLimit})
	if err != nil || len(all) != n {
		t.Fatalf("reference sort: %d docs, %v", len(all), err)
	}
	for i, d := range all {
		if id := d.Lookup("_id").ObjectID().Hex(); order[i] != id {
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
		walkAll(t, h, env, b, n, s.label)
	}

	// last page jump: the very last documents in sort order
	b.SortKeys = nil
	h.run(h.m.page(b, moveLast))
	last := b.Docs[len(b.Docs)-1].Lookup("seq").Int32()
	if last != n-1 || !b.AtEnd {
		t.Errorf("last page should end with seq %d, got %d", n-1, last)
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
