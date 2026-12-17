package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/theduman/mongodiode/internal/tuikit/spin"
	"image/color"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/tuikit/style"
)

// ---------------------------------------------------------------- fake source

type fakeSource struct {
	finds     []readonly.FindQuery
	est       int64
	twoDBs    bool          // Databases also returns crm (with a leads collection)
	block     bool          // Find/Count wait until their context is cancelled
	stopped   chan struct{} // receives one value per cancelled blocking call
	listedDBs int           // Databases calls
	estHang   string        // Estimated on this collection waits until its context ends
	findErr   error         // returned by Find when set
}

func (f *fakeSource) wait(ctx context.Context) error {
	<-ctx.Done()
	f.stopped <- struct{}{}
	return ctx.Err()
}

func (f *fakeSource) Conn() config.Connection {
	return config.Connection{Name: "fake", URI: "mongodb://127.0.0.1:27017", ReadPreference: "secondaryPreferred"}
}
func (f *fakeSource) ServerInfo() readonly.Info {
	return readonly.Info{Version: "8.0.0", Topology: "standalone", NoAuth: true}
}
func (f *fakeSource) Close() error { return nil }
func (f *fakeSource) Databases(context.Context) ([]readonly.DBInfo, error) {
	f.listedDBs++
	if f.twoDBs {
		return []readonly.DBInfo{{Name: "crm"}, {Name: "shop"}}, nil
	}
	return []readonly.DBInfo{{Name: "shop"}}, nil
}
func (f *fakeSource) Collections(_ context.Context, db string) ([]readonly.CollInfo, error) {
	if db == "crm" {
		return []readonly.CollInfo{{Name: "leads"}}, nil
	}
	return []readonly.CollInfo{{Name: "orders"}, {Name: "users"}}, nil
}
func (f *fakeSource) Indexes(_ context.Context, _, coll string) ([]readonly.IndexInfo, error) {
	ix := []readonly.IndexInfo{{Name: "_id_", Keys: []readonly.IndexKey{{Field: "_id", Dir: "1"}}}}
	if coll == "orders" {
		ix = append(ix, readonly.IndexInfo{Name: "status_1__id_1", Keys: []readonly.IndexKey{{Field: "status", Dir: "1"}, {Field: "_id", Dir: "1"}}},
			readonly.IndexInfo{Name: "userId_1", Keys: []readonly.IndexKey{{Field: "userId", Dir: "1"}}})
	}
	return ix, nil
}

var fakeUserID = bson.NewObjectID()

func fakeDocs(coll string, n int) []bson.Raw {
	var out []bson.Raw
	for i := 0; i < n; i++ {
		var d bson.D
		if coll == "orders" {
			d = bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "userId", Value: fakeUserID},
				{Key: "status", Value: []string{"new", "paid"}[i%2]},
				{Key: "items", Value: bson.A{bson.D{{Key: "sku", Value: "A"}}}},
				{Key: "meta", Value: bson.D{{Key: "src", Value: "web"}}}}
			if i == 1 {
				d = append(d, bson.E{Key: "note", Value: nil})
			}
		} else {
			d = bson.D{{Key: "_id", Value: fakeUserID}, {Key: "name", Value: fmt.Sprint("u", i)}}
		}
		raw, _ := bson.Marshal(d)
		out = append(out, raw)
	}
	return out
}

func (f *fakeSource) Find(ctx context.Context, _, coll string, q readonly.FindQuery) ([]bson.Raw, error) {
	if f.block {
		return nil, f.wait(ctx)
	}
	if f.findErr != nil {
		return nil, f.findErr
	}
	f.finds = append(f.finds, q)
	return fakeDocs(coll, f.size(coll, int(q.Limit))), nil
}
func (f *fakeSource) Count(ctx context.Context, _, _ string, _ bson.D) (int64, error) {
	if f.block {
		return 0, f.wait(ctx)
	}
	return 5, nil
}
func (f *fakeSource) Estimated(ctx context.Context, _, coll string) (int64, error) {
	if coll == f.estHang {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return f.est, nil
}
func (f *fakeSource) Sample(_ context.Context, _, coll string, _ int) ([]bson.Raw, error) {
	return fakeDocs(coll, f.size(coll, 50)), nil
}

// size: users has 3 docs, orders 5 — or a full page when the fake pretends
// to be a huge collection.
func (f *fakeSource) size(coll string, limit int) int {
	switch {
	case coll == "users":
		return 3
	case f.est > 1000:
		return limit
	}
	return 5
}

// ---------------------------------------------------------------- harness

type harness struct {
	wait    time.Duration // how long a command may run before it is treated as a timer
	t       *testing.T
	m       *Model
	src     *fakeSource
	now     time.Time
	clip    string
	store   *fakeStore
	dialed  []config.Connection // every Connect call
	dialErr error               // returned by Connect when set
}

type fakeStore struct {
	saved     []config.Connection
	passwords map[string]string
	saveErr   error // returned by Save when set
}

func (s *fakeStore) Save(c []config.Connection) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	if err := config.Check(c); err != nil {
		return err
	}
	s.saved = append([]config.Connection(nil), c...)
	return nil
}
func (s *fakeStore) SetPassword(n, pw string) error { s.passwords[n] = pw; return nil }
func (s *fakeStore) DeletePassword(n string) error  { delete(s.passwords, n); return nil }
func (s *fakeStore) KeepPassword(n string) (func() error, error) {
	pw, ok := s.passwords[n]
	return func() error {
		if ok {
			s.passwords[n] = pw
		} else {
			delete(s.passwords, n)
		}
		return nil
	}, nil
}
func (s *fakeStore) CopyPassword(o, n string) error {
	if pw, ok := s.passwords[o]; ok {
		s.passwords[n] = pw
	} else {
		delete(s.passwords, n)
	}
	return nil
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, src: &fakeSource{est: 5}, now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
		store: &fakeStore{passwords: map[string]string{}}}
	h.m = New(Options{
		Conns:       []config.Connection{{Name: "fake", URI: "mongodb://127.0.0.1:27017", ReadPreference: "secondaryPreferred"}},
		InitialConn: "fake",
		Connect: func(_ context.Context, c config.Connection) (Source, error) {
			h.dialed = append(h.dialed, c)
			if h.dialErr != nil {
				return nil, h.dialErr
			}
			return h.src, nil
		},
		Store:     h.store,
		Clipboard: func(s string) error { h.clip = s; return nil },
		Now:       func() time.Time { return h.now },
	})
	spinTick = func() tea.Cmd { return nil } // the test clock stands still
	h.send(tea.WindowSizeMsg{Width: 130, Height: 32})
	h.run(h.m.Init())
	return h
}

func (h *harness) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		h.send(msg)
	case <-time.After(max(h.wait, 150*time.Millisecond)):
	}
}

func (h *harness) send(msg tea.Msg) {
	switch msg := msg.(type) {
	case nil:
		return
	case tea.BatchMsg:
		for _, c := range msg {
			h.run(c)
		}
		return
	}
	_, cmd := h.m.Update(msg)
	h.run(cmd)
}

func (h *harness) keys(ks ...string) {
	for _, k := range ks {
		var msg tea.KeyPressMsg
		switch k {
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "shift+tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "ctrl+d", "ctrl+u", "ctrl+t", "ctrl+c", "ctrl+e", "ctrl+a", "ctrl+s", "ctrl+f", "ctrl+b", "ctrl+x":
			msg = tea.KeyPressMsg{Code: rune(k[5]), Mod: tea.ModCtrl}
		default:
			r := []rune(k)
			msg = tea.KeyPressMsg{Code: r[0], Text: k}
		}
		h.send(msg)
	}
}

func (h *harness) typeText(s string) {
	for _, r := range s {
		h.keys(string(r))
	}
}

func (h *harness) click(x, y int) {
	h.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	h.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func (h *harness) screen() string { return ansi.Strip(h.m.render()) }

// ---------------------------------------------------------------- tests

func TestFinderOpensNewBuffer(t *testing.T) {
	h := newHarness(t)
	h.keys("space", "space")
	h.typeText("orders")
	h.keys("enter")
	h.keys("space", "space")
	h.typeText("users")
	h.keys("enter")
	h.keys("space", "space")
	h.typeText("orders")
	if !strings.Contains(h.screen(), "[1]") {
		t.Errorf("open collection should be tagged [1]")
	}
	h.keys("enter") // the finder always opens a new buffer
	if len(h.m.buffers) != 3 || h.m.curBuf().Title() != "orders (2)" {
		t.Fatalf("finder should open a copy: %d buffers, %v", len(h.m.buffers), h.m.curBuf().Title())
	}
	for i, l := range strings.Split(h.m.render(), "\n") {
		if w := ansi.StringWidth(l); w > 130 {
			t.Errorf("line %d is %d wide", i, w)
		}
	}
}

func TestTableColumnsAndCells(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	b.View = viewTable
	if strings.Join(b.Columns, ",") != "_id,userId,status,items,meta,note" {
		t.Fatalf("columns: %v", b.Columns)
	}
	s := h.screen()
	for _, want := range []string{"[1]", "{…1}", "null", "—"} {
		if !strings.Contains(s, want) {
			t.Errorf("screen should contain %q:\n%s", want, s)
		}
	}
}

func TestViewsAndTree(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	b.View = viewTable
	h.keys("j", "l", "l", "l") // row 2, column items
	h.keys("enter")            // open in tree with items expanded
	if b.View != viewTree {
		t.Fatalf("enter should open the tree view")
	}
	n, ok := b.treeCurrent()
	if !ok || n.doc != 1 || n.path != "items" || !b.expanded["1/items"] {
		t.Fatalf("tree cursor: %+v", n)
	}
	h.keys("j") // first array element
	n, _ = b.treeCurrent()
	if n.path != "items.0" || n.key != "[0]" {
		t.Errorf("array element node: %+v", n)
	}
	h.keys("z", "M")
	if len(b.expanded) != 0 {
		t.Errorf("zM should collapse everything")
	}
	h.keys("z", "R")
	if !b.expanded["0/"] || !b.expanded["0/meta"] {
		t.Errorf("zR should expand docs and nested containers: %v", b.expanded)
	}
	h.keys("tab")
	if b.View != viewIndexes {
		t.Errorf("tab → Indexes view")
	}
	h.keys("tab")
	if b.View != viewJSON || !strings.Contains(h.screen(), `"status"`) {
		t.Errorf("tab → JSON view")
	}
	h.keys("y", "y")
	if !strings.Contains(h.clip, `"userId" : ObjectId("`) {
		t.Errorf("yy should copy the document: %q", h.clip)
	}
	h.keys("tab")
	if b.View != viewTable {
		t.Errorf("tab cycles back to table")
	}
}

func TestQuickFilterTypesAndFollow(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	b.View = viewTable
	h.keys("l", "l", "=") // status
	if b.Query != `{status: "new"}` {
		t.Fatalf("quick filter: %s", b.Query)
	}
	last := h.src.finds[len(h.src.finds)-1]
	if got := fmt.Sprint(last.Filter); got != `{"status":"new"}` {
		t.Errorf("filter not sent: %s", got)
	}
	h.keys("l", "=")      // items is an array: refused
	h.keys("h", "h", "=") // userId (ObjectId) is added to the typed query
	if want := `{status: "new", userId: ObjectId("` + fakeUserID.Hex() + `")}`; b.Query != want {
		t.Fatalf("second quick filter:\n got %s\nwant %s", b.Query, want)
	}
	h.keys("space", "F")
	if b.Query != "" {
		t.Errorf("clear filter")
	}
	h.keys("g", "f") // userId → users
	u := h.m.curBuf()
	if u.Coll != "users" || u.Query != `{_id: ObjectId("`+fakeUserID.Hex()+`")}` {
		t.Fatalf("follow: %s %s", u.Coll, u.Query)
	}
	if !strings.Contains(h.screen(), "ObjectId") {
		t.Errorf("the query bar should show the typed query")
	}
}

func TestGuessCollection(t *testing.T) {
	colls := []string{"users", "categories", "boxes", "Company"}
	cases := map[string]string{"userId": "users", "user_id": "users", "categoryId": "categories",
		"boxId": "boxes", "companyId": "Company", "nopeId": ""}
	for f, want := range cases {
		if got := guessCollection(f, colls); got != want {
			t.Errorf("%s → %q want %q", f, got, want)
		}
	}
}

func compLabels(m *Model) string {
	var ls []string
	for _, it := range m.comp.items {
		ls = append(ls, it.label)
	}
	return strings.Join(ls, ",")
}

func TestQueryBarFieldsWithCompletion(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	h.run(h.m.loadMeta("fake", "shop", "orders", true))
	b := h.m.curBuf()

	// Projection: field completion, then 1/0 is offered right away
	h.keys("space", "p")
	if h.m.mode != modeBar || h.m.field != fProj || h.m.input.String() != "{}" {
		t.Fatalf("␣p should edit Projection with {} prefilled: %v %d %q", h.m.mode, h.m.field, h.m.input.String())
	}
	h.typeText("sta")
	if !h.m.comp.open || h.m.comp.items[0].label != "status" {
		t.Fatalf("field completion: %s", compLabels(h.m))
	}
	h.keys("tab")
	if h.m.input.String() != "{status: }" || compLabels(h.m) != "1,0" {
		t.Fatalf("after accept: %q, list %s", h.m.input.String(), compLabels(h.m))
	}
	h.keys("enter") // accept 1
	// Sort: indexed fields are marked, then 1 / -1
	h.keys("tab")
	h.typeText("sta")
	if !strings.Contains(h.m.comp.items[0].detail, "⚡") {
		t.Errorf("status is indexed: %q", h.m.comp.items[0].detail)
	}
	h.keys("enter", "down", "enter")
	if h.m.input.String() != "{status: -1}" {
		t.Fatalf("sort text: %q", h.m.input.String())
	}
	h.keys("tab")
	h.typeText("2x") // Skip takes digits only
	h.keys("tab")
	h.typeText("10")
	// Query: values from the current page, quoted completion
	h.keys("tab")
	if h.m.field != fQuery {
		t.Fatalf("tab should cycle back to Query, at %d", h.m.field)
	}
	h.typeText("sta")
	h.keys("enter")
	if !h.m.comp.open || !strings.Contains(compLabels(h.m), `"paid"`) {
		t.Fatalf("page values for status: %s", compLabels(h.m))
	}
	h.typeText(`"pa`)
	if compLabels(h.m) != `"paid"` {
		t.Fatalf("quoted value completion: %s", compLabels(h.m))
	}
	h.keys("enter")
	if h.m.input.String() != `{status: "paid"}` {
		t.Fatalf("query text: %q", h.m.input.String())
	}
	h.keys("enter") // apply all five fields
	if h.m.mode != modeNormal {
		t.Fatalf("enter should apply: %s", h.m.msg)
	}
	if b.Query != `{status: "paid"}` || b.Proj != "{status: 1}" || b.Sort != "{status: -1}" ||
		len(b.SortKeys) != 1 || b.SortKeys[0] != (filter.SortKey{Field: "status", Desc: true}) || b.Skip != 2 || b.Limit != 10 {
		t.Fatalf("applied: %+v", b)
	}
	last := h.src.finds[len(h.src.finds)-1]
	if fmt.Sprint(last.Filter) != `{"status":"paid"}` || fmt.Sprint(last.Projection) != `{"status":{"$numberInt":"1"}}` ||
		fmt.Sprint(last.Sort) != `{"status":{"$numberInt":"-1"},"_id":{"$numberInt":"-1"}}` || last.Skip != 2 || last.Limit != 10 {
		t.Errorf("find: %v %v %v skip=%d limit=%d", last.Filter, last.Projection, last.Sort, last.Skip, last.Limit)
	}
	if strings.Join(b.Columns, ",") != "_id,status" {
		t.Errorf("inclusion projection columns: %v", b.Columns)
	}
	if b.Offset != 2 || !strings.Contains(h.screen(), "3–") {
		t.Errorf("skip should move the row numbers: offset %d", b.Offset)
	}

	// read-only guard: server-side JavaScript is refused before any query
	n := len(h.src.finds)
	h.keys("space", "f")
	h.m.input.SetValue(`{$where: "sleep(1000)"}`)
	h.keys("enter")
	if h.m.mode != modeBar || h.m.field != fQuery || !strings.Contains(h.m.msg, "not allowed") {
		t.Errorf("$where must be refused: mode %v msg %q", h.m.mode, h.m.msg)
	}
	h.m.input.SetValue(`{status: "paid"}`)
	h.keys("tab")
	h.m.input.SetValue(`{x: {$function: {body: "1", args: [], lang: "js"}}}`)
	h.keys("enter")
	if h.m.field != fProj || !strings.Contains(h.m.msg, "$function") {
		t.Errorf("$function in projection must be refused: %q", h.m.msg)
	}
	h.m.setField(fSort)
	h.m.input.SetValue(`{a: 2}`)
	h.keys("enter")
	if h.m.field != fSort || !strings.Contains(h.m.msg, "direction") {
		t.Errorf("bad sort direction must explain itself: %q", h.m.msg)
	}
	h.keys("esc")
	if h.m.mode != modeNormal || b.Query != `{status: "paid"}` || len(h.src.finds) != n {
		t.Errorf("esc must discard the drafts without querying")
	}
	h.keys("space", "S", "space", "P")
	if b.Sort != "" || b.SortKeys != nil || b.Proj != "" {
		t.Errorf("clear sort/projection: %q %v %q", b.Sort, b.SortKeys, b.Proj)
	}
}

func TestMouseSwitcherAndTabs(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	h.run(h.m.openColl("fake", "shop", "users", false, ""))
	h.click(h.m.mainRect().x+2, tabsY)
	b := h.m.curBuf()
	if b.Coll != "orders" {
		t.Fatalf("tab click")
	}
	mr := h.m.mainRect()
	items, _ := h.m.switcherLayout(b, mr.w)
	for _, it := range items {
		if it.what == "tree" {
			h.click(mr.x+it.x0+1, mr.y+2)
		}
	}
	if b.View != viewTree {
		t.Fatalf("clicking Tree should switch view")
	}
	// click the first document's arrow → expand
	cr := h.m.contentRect()
	h.click(cr.x, cr.y+1)
	if !b.expanded["0/"] {
		t.Errorf("arrow click should expand the document")
	}
	// bar click → edit that field; clicking elsewhere cancels
	l := layoutBar(mr.w)
	h.click(mr.x+l[fSort].x+2, mr.y+1)
	if h.m.mode != modeBar || h.m.field != fSort {
		t.Errorf("sort box click should edit Sort: %v %d", h.m.mode, h.m.field)
	}
	h.click(mr.x+l[fQuery].x+2, mr.y)
	if h.m.field != fQuery {
		t.Errorf("query box click should switch field")
	}
	h.click(0, 0)
	if h.m.mode != modeNormal {
		t.Errorf("outside click cancels editing")
	}
	// ✕ clears an applied field
	h.run(h.m.applyQuery(b, `{status: "new"}`, ""))
	h.click(mr.x+h.m.clearX(b, fQuery, l[fQuery]), mr.y)
	if b.Query != "" {
		t.Errorf("✕ should clear the query: %q", b.Query)
	}
	// double click a container cell in table view opens tree on that field
	b.View = viewTable
	gr := h.m.contentRect()
	g := h.m.gridParams(b)
	_ = g
	h.m.focusSide = false
	b.CurCol = 3 // items
	h.now = h.now.Add(time.Second)
	x := gr.x + 1
	for i, c := range b.Columns {
		if c == "items" {
			b.CurCol = i
		}
	}
	h.keys("enter")
	if b.View != viewTree || !b.expanded["0/items"] {
		t.Errorf("enter on items should open tree at items: view=%v", b.View)
	}
	_ = x
}

func TestSidebarSchemaAndIndexes(t *testing.T) {
	h := newHarness(t)
	h.m.expanded[dbKey("fake", "shop")] = true
	h.send(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	h.keys("h", "j", "j", "l") // fake → shop → orders → expand
	if !h.m.expanded[collKey("fake", "shop", "orders")] {
		t.Fatalf("expand collection")
	}
	s := h.screen()
	if !strings.Contains(s, "⚡ status") || !strings.Contains(s, "Schema (") {
		t.Fatalf("index and schema nodes expected:\n%s", s)
	}
	h.keys("G", "k", "enter") // last node is "users"; the one above is orders' schema node
	if p, ok := h.m.popup.(*textPopup); !ok || !strings.Contains(p.title, "Schema") {
		t.Errorf("schema node should open the schema panel")
	}
}

// Every open connection is a root of the sidebar tree; x on one, or ctrl-x
// in the ␣c picker, disconnects it and closes only its buffers.
// Without a connection named on the command line, the app asks which one to
// use, even when there is only one.
func TestStartsWithThePicker(t *testing.T) {
	var dialed int
	m := New(Options{
		Conns: []config.Connection{{Name: "only", URI: "mongodb://127.0.0.1:27017"}},
		Connect: func(context.Context, config.Connection) (Source, error) {
			dialed++
			return &fakeSource{}, nil
		},
		Store: &fakeStore{passwords: map[string]string{}},
	})
	if cmd := m.Init(); cmd != nil {
		cmd()
	}
	if pp, ok := m.popup.(*pickerPopup); !ok || pp.kind != pkConns || dialed != 0 || len(m.sources) != 0 {
		t.Fatalf("want the connection picker and no connection: popup=%T dialed=%d", m.popup, dialed)
	}

	// no connections at all: wait in the new-connection form, connect nowhere
	m = New(Options{
		Connect: func(context.Context, config.Connection) (Source, error) {
			dialed++
			return &fakeSource{}, nil
		},
		Store: &fakeStore{passwords: map[string]string{}},
	})
	if cmd := m.Init(); cmd != nil {
		cmd()
	}
	if f, ok := m.popup.(*connForm); !ok || f.orig != "" || dialed != 0 {
		t.Fatalf("want the new-connection form: popup=%T dialed=%d", m.popup, dialed)
	}
}

func TestSidebarConnectionTree(t *testing.T) {
	h := newHarness(t)
	h.m.opts.Conns = append(h.m.opts.Conns, config.Connection{Name: "second", URI: "mongodb://10.0.0.2:27017", Database: "shop"})
	h.keys("space", "c", "down", "enter") // connect the second one; the first stays open
	if len(h.m.sources) != 2 || h.m.active != "second" {
		t.Fatalf("both must be open: %d active=%q", len(h.m.sources), h.m.active)
	}
	var roots []string
	for _, n := range h.m.sideNodes() {
		if n.kind == nodeConn {
			roots = append(roots, n.label)
		}
	}
	if strings.Join(roots, ",") != "fake,second" {
		t.Fatalf("roots: %v", roots)
	}

	// the finder searches both connections, the active one first
	h.keys("space", "space")
	pp := h.m.popup.(*pickerPopup)
	if n := len(pp.p.Items); n != 4 || pp.p.Items[0].Label != "second · shop.orders" || pp.p.Items[2].Label != "fake · shop.orders" {
		t.Fatalf("finder items: %+v", pp.p.Items)
	}
	h.typeText("shop") // only names are searched, not the connection or database
	if n := pp.p.Count(); n != 0 {
		t.Fatalf("database name must not match: %d", n)
	}
	h.keys("esc", "space", "space")
	pp = h.m.popup.(*pickerPopup)
	h.typeText("ers") // orders and users, on both connections
	if n := pp.p.Count(); n != 4 {
		t.Fatalf("ers: %d", n)
	}
	for range 4 {
		if it, _ := pp.p.Selected(); strings.HasPrefix(it.Label, "fake · ") && strings.HasSuffix(it.Label, "users") {
			break
		}
		h.keys("down")
	}
	h.keys("enter")
	if b := h.m.curBuf(); b == nil || b.Conn != "fake" || h.m.active != "fake" {
		t.Fatalf("finder should open fake's users: %+v", b)
	}
	if s := h.screen(); !strings.Contains(s, "Connections") || !strings.Contains(s, "orders") {
		t.Fatalf("both trees expected:\n%s", s)
	}

	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	h.run(h.m.openColl("second", "shop", "users", false, ""))
	h.send(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	h.keys("h")
	h.m.revealConn("second")
	h.keys("x")
	if _, ok := h.m.sources["second"]; ok || len(h.m.buffers) != 2 || h.m.buffers[0].Conn != "fake" || h.m.buffers[1].Conn != "fake" || h.m.active != "fake" {
		t.Fatalf("x must drop only second: sources=%d buffers=%d active=%q", len(h.m.sources), len(h.m.buffers), h.m.active)
	}

	h.keys("space", "c", "ctrl+x") // picker: disconnect fake
	if len(h.m.sources) != 0 || len(h.m.buffers) != 0 || h.m.active != "" {
		t.Fatalf("ctrl-x must drop fake: sources=%d buffers=%d", len(h.m.sources), len(h.m.buffers))
	}
	if pp, ok := h.m.popup.(*pickerPopup); !ok || pp.kind != pkConns {
		t.Fatalf("the picker should stay open: %T", h.m.popup)
	}
	if n := h.m.sideNodes(); len(n) != 1 || n[0].kind != nodeNote {
		t.Fatalf("empty tree: %+v", n)
	}
}

// A stuck estimate times out and does not hold back the other counts.
func TestEstimatesDoNotWaitForAStuckCollection(t *testing.T) {
	defer func(d time.Duration) { estimateTimeout = d }(estimateTimeout)
	estimateTimeout = 30 * time.Millisecond
	h := newHarness(t)
	h.src.est, h.src.estHang = 42, "orders"
	h.run(h.m.loadEstimates("fake", h.m.colls["fake"]))
	est := map[string]int64{}
	for _, c := range h.m.colls["fake"] {
		est[c.name] = c.est
	}
	if est["users"] != 42 || est["orders"] == 42 {
		t.Fatalf("estimates: %v", est)
	}
}

// / n N work in every view and the status bar shows [current/total].
func TestSearchInEveryView(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	status := func(want string) {
		t.Helper()
		if s := h.screen(); !strings.Contains(s, want) {
			t.Fatalf("status should show %q:\n%s", want, s)
		}
	}

	// JSON (default view): "paid" is on docs 2 and 4
	h.keys("/")
	h.typeText("PA")
	status("/PA [0/2]") // matches light up while typing
	h.keys("esc")
	if strings.Contains(h.screen(), "/PA [") {
		t.Fatalf("esc should drop the typed search")
	}
	h.keys("/")
	h.typeText("PAID") // ignores case
	h.keys("enter")
	lines, _ := b.jsonPage()
	if b.jsonHit == 0 || !strings.Contains(lines[b.jsonHit-1], `"paid"`) {
		t.Fatalf("json hit: %d", b.jsonHit)
	}
	status("/PAID [1/2]")
	h.keys("n")
	status("/PAID [2/2]")
	h.keys("n") // wraps
	status("/PAID [1/2]")
	h.keys("N")
	status("/PAID [2/2]")

	// Tree: "web" is inside the collapsed meta of every document
	b.View, b.expanded, b.treeCursor = viewTree, map[string]bool{}, 0
	h.keys("/")
	h.typeText("web")
	h.keys("enter")
	if n, ok := b.treeCurrent(); !ok || n.doc != 0 || n.path != "meta.src" || !b.expanded["0/meta"] {
		t.Fatalf("tree hit: %+v", n)
	}
	status("/web [1/5]")
	h.keys("N") // wraps to the last document
	if n, _ := b.treeCurrent(); n.doc != 4 || n.path != "meta.src" {
		t.Fatalf("tree N: %+v", n)
	}
	status("/web [5/5]")

	// Table
	b.View, b.CurRow, b.CurCol = viewTable, 0, 0
	h.keys("/")
	h.typeText("paid")
	h.keys("enter")
	if b.CurRow != 1 {
		t.Fatalf("table hit row %d", b.CurRow)
	}
	status("/paid [1/2]")

	h.keys("/")
	h.typeText("nothing-like-this")
	h.keys("enter")
	status("[0/0]")
}

func TestQueryBarAutoPair(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	h.keys("space", "f")
	h.typeText("note: {$in: [1, 2]}")
	if got := h.m.input.String(); got != "{note: {$in: [1, 2]}}" {
		t.Fatalf("auto-closed braces: %q", got)
	}
	h.keys("esc", "space", "f")
	h.m.input.SetValue("{a: {b: 1}")
	h.keys("enter")
	if !strings.Contains(h.m.msg, "unclosed '{'") {
		t.Errorf("unbalanced braces should be explained: %q", h.m.msg)
	}
}

func TestJSONViewIsDefaultStackedAndScrollsSideways(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	if b.View != viewJSON {
		t.Fatalf("default view: %v", b.View)
	}
	s := h.screen()
	if !strings.Contains(s, `"status" : "new"`) || !strings.Contains(s, `ObjectId("`) || !strings.Contains(s, " 2 {") {
		t.Fatalf("the page's documents should be listed one after another:\n%s", s)
	}

	// a long value is not shortened: it runs to the right and l scrolls to it
	long := strings.Repeat("x", 300) + "END"
	d1, _ := bson.Marshal(bson.D{{Key: "_id", Value: 1}, {Key: "text", Value: long}})
	d2, _ := bson.Marshal(bson.D{{Key: "_id", Value: 2}, {Key: "n", Value: 7}})
	b.Docs = []bson.Raw{d1, d2}
	if s := h.screen(); strings.Contains(s, "END") || strings.Contains(s, "x…") {
		t.Fatalf("END must be off screen, without an ellipsis:\n%s", s)
	}
	for i := 0; i < 80; i++ {
		h.keys("l")
	}
	if s := h.screen(); !strings.Contains(s, "END") {
		t.Fatalf("l should scroll right to the end of the value:\n%s", s)
	}
	h.keys("0")
	if b.jsonLeft != 0 {
		t.Fatalf("0 should scroll back: %d", b.jsonLeft)
	}

	// J / K and scrolling follow the documents
	h.keys("J")
	if b.CurRow != 1 {
		t.Fatalf("J: %d", b.CurRow)
	}
	h.keys("K")
	if b.CurRow != 0 {
		t.Fatalf("K: %d", b.CurRow)
	}
	h.keys("J", "y", "y")
	if !strings.Contains(h.clip, `"n" : `) || !strings.Contains(h.clip, `"_id" : `) {
		t.Fatalf("yy copies the current document: %s", h.clip)
	}
}

func TestJSONScrollMovesCurrentDocument(t *testing.T) {
	h := newHarness(t)
	h.src.est = 5000 // full pages: far more lines than the screen
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	_, starts := b.jsonPage()
	for range starts[2] {
		h.keys("j")
	}
	if b.CurRow != 2 || b.jsonScroll != 0 {
		t.Fatalf("top line is document 3's first line: cur=%d scroll=%d", b.CurRow, b.jsonScroll)
	}
	s := h.screen()
	if strings.Contains(s, "Document") || !strings.Contains(s, "│ 1–50 of") {
		t.Fatalf("the range must be shown once, on the JSON view's first line:\n%s", s)
	}
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "JSON") && strings.Contains(l, "◀") && strings.Contains(l, "1–50") {
			t.Fatalf("the switcher line must not show the range in the JSON view: %q", l)
		}
	}
	h.keys("G")
	if b.CurRow != len(b.Docs)-1 && b.CurRow != len(b.Docs)-2 {
		t.Fatalf("G should reach the last documents: %d", b.CurRow)
	}
}

func TestPagingKeysCtrlFAndG(t *testing.T) {
	h := newHarness(t)
	h.src.est = 5000
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	h.keys("ctrl+f")
	if b.Offset != int64(DefaultLimit) {
		t.Fatalf("ctrl+f: offset %d", b.Offset)
	}
	h.keys("ctrl+b")
	if b.Offset != 0 || !b.AtStart {
		t.Fatalf("ctrl+b: offset %d", b.Offset)
	}
	h.keys("g", ">")
	if !b.AtEnd {
		t.Fatal("g> should open the last page")
	}
	h.keys("g", "<")
	if !b.AtStart || b.Offset != 0 {
		t.Fatalf("g<: offset %d", b.Offset)
	}
}

func TestHelpTextFitsNarrowScreen(t *testing.T) {
	h := newHarness(t)
	h.send(tea.WindowSizeMsg{Width: 70, Height: 40})
	h.keys("?")
	for _, l := range h.m.helpLines(h.m.popup.(*helpPopup), 70-4-4) {
		if w := ansi.StringWidth(l.text); w > 70-4-4 {
			t.Fatalf("help line wider than the popup (%d): %q", w, ansi.Strip(l.text))
		}
	}
}

// The palette follows the terminal background: Init asks for it and the
// answer switches between the dark and light palette.
func TestThemeFollowsTerminalBackground(t *testing.T) {
	t.Cleanup(func() { style.SetDark(true) })
	asked := false
	want := reflect.TypeOf(tea.RequestBackgroundColor())
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				walk(c)
			}
		} else if reflect.TypeOf(msg) == want {
			asked = true
		}
	}
	h := newHarness(t)
	walk(h.m.Init())
	if !asked {
		t.Errorf("Init must request the terminal background colour")
	}

	h.send(tea.BackgroundColorMsg{Color: color.White})
	if style.Fg != style.LightPalette.Fg {
		t.Errorf("a light background must switch to the light palette")
	}
	h.send(tea.BackgroundColorMsg{Color: color.Black})
	if style.Fg != style.DarkPalette.Fg {
		t.Errorf("a dark background must switch to the dark palette")
	}
}

// Without colours (NO_COLOR, TERM=dumb) backgrounds are dropped, so the
// cursor must still show: reverse video survives the ASCII profile.
func TestNoColorCursorVisible(t *testing.T) {
	t.Cleanup(func() { style.SetNoColor(false) })
	asciiScreen := func(h *harness) string {
		var b strings.Builder
		w := &colorprofile.Writer{Forward: &b, Profile: colorprofile.ASCII}
		if _, err := w.Write([]byte(h.m.View().Content)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	reverse := regexp.MustCompile(`\x1b\[[0-9;]*\b7m`)

	h := newHarness(t)
	h.send(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	if reverse.MatchString(asciiScreen(h)) {
		t.Fatalf("with colours nothing should be reversed")
	}
	h.send(tea.ColorProfileMsg{Profile: colorprofile.ASCII})
	if !reverse.MatchString(asciiScreen(h)) {
		t.Errorf("without colours the cursor must be drawn in reverse video")
	}
}

func TestLeaderBDigitJumpsToBuffer(t *testing.T) {
	h := newHarness(t)
	for _, tb := range []string{"orders", "users", "items"} {
		h.run(h.m.openColl("fake", "shop", tb, false, ""))
	}
	h.keys("space", "b", "1")
	if h.m.cur != 0 || h.m.popup != nil {
		t.Fatalf("␣b1: cur=%d popup=%v", h.m.cur, h.m.popup)
	}
	h.keys("space", "b", "3")
	if h.m.cur != 2 || h.m.popup != nil {
		t.Fatalf("␣b3: cur=%d popup=%v", h.m.cur, h.m.popup)
	}
	// no buffer 9: the digit is typed into the search instead
	h.keys("space", "b", "9")
	if p, ok := h.m.popup.(*pickerPopup); !ok || p.p.Query() != "9" || h.m.cur != 2 {
		t.Fatalf("␣b9 should stay in the list: cur=%d popup=%v", h.m.cur, h.m.popup)
	}
	h.keys("esc")
	// once a search is typed, digits are part of it
	h.keys("space", "b", "u", "1")
	if p, ok := h.m.popup.(*pickerPopup); !ok || p.p.Query() != "u1" || h.m.cur != 2 {
		t.Fatalf("digits after a search: cur=%d popup=%v", h.m.cur, h.m.popup)
	}
}

// ctrl+d / ctrl+u move the view with the cursor, like Vim: the cursor keeps
// its place on the screen instead of only moving down to the last line.
func TestHalfScreenScrollsView(t *testing.T) {
	h := newHarness(t)
	h.src.est = 5000
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	b.View = viewTable
	half := h.m.contentHeight() / 2
	h.screen()
	for i, c := range []struct {
		key      string
		row, top int
	}{{"ctrl+d", half, half}, {"ctrl+d", 2 * half, 2 * half}, {"ctrl+u", half, half}, {"ctrl+u", 0, 0}} {
		h.keys(c.key)
		h.screen()
		if b.CurRow != c.row || b.Top != c.top {
			t.Fatalf("step %d %s: row=%d top=%d, want row=%d top=%d", i, c.key, b.CurRow, b.Top, c.row, c.top)
		}
	}
}

// The JSON view has a line cursor: yc copies the field's value under it and
// = adds the field to the query, like in the table and the tree.
func TestJSONLineCursor(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, "")) // JSON is the default view
	b := h.m.curBuf()
	h.keys("y", "c")
	if !strings.Contains(h.m.msg, "field") {
		t.Fatalf("yc on the opening brace should say to move to a field: %q", h.m.msg)
	}
	h.keys("j", "j", "j") // "status" : "new"
	h.keys("y", "c")
	if h.clip != "new" {
		t.Fatalf("yc: %q", h.clip)
	}
	h.keys("j", "j", "j") // "sku" : "A" inside items[0]
	h.keys("y", "c")
	if h.clip != "A" {
		t.Fatalf("yc nested: %q", h.clip)
	}
	h.keys("=")
	if !strings.Contains(b.Query, `items.0.sku`) || !strings.Contains(b.Query, `"A"`) {
		t.Fatalf("= nested: %s", b.Query)
	}
	h.keys("space", "F")

	// the cursor moves into the next document
	_, starts := b.jsonPage()
	for range starts[1] {
		h.keys("j")
	}
	if b.CurRow != 1 {
		t.Fatalf("cursor on document 2's first line: cur=%d", b.CurRow)
	}
	h.keys("j", "j", "j", "=") // document 2's status
	if b.Query != `{status: "paid"}` {
		t.Fatalf("= on document 2: %s", b.Query)
	}

	// a click puts the cursor on the line
	h.keys("space", "F")
	h.screen()
	cr := h.m.contentRect()
	h.click(cr.x+10, cr.y+1+3) // 4th line of the first document: status
	h.keys("y", "c")
	if h.clip != "new" {
		t.Fatalf("click then yc: %q", h.clip)
	}

	// ctrl+d moves the view and the cursor by half a screen
	h.src.est = 5000
	h.run(h.m.loadPage(b, moveFirst))
	h.screen()
	half := (h.m.contentHeight() - 1) / 2
	h.keys("ctrl+d")
	h.screen()
	if b.jsonCursor() != half || b.jsonView != half {
		t.Fatalf("ctrl+d: cursor=%d view=%d, want %d", b.jsonCursor(), b.jsonView, half)
	}
}

// While a query runs, a spinner turns in the tab, the status bar and the
// empty grid, next to the time the query has been running.
func TestSpinnerWhileQueryRuns(t *testing.T) {
	h := newHarness(t)
	ticks := 0
	spinTick = func() tea.Cmd { ticks++; return nil }
	h.m.spinning = false // the stub never sends the tick that would clear it
	h.src.block = true
	h.keys(":")
	h.typeText("e orders")
	h.keys("enter")
	if ticks != 1 {
		t.Fatalf("a running query starts the spinner once: %d ticks", ticks)
	}
	h.send(spinMsg{})
	if ticks != 2 {
		t.Fatalf("the spinner keeps turning while the query runs: %d ticks", ticks)
	}
	h.now = h.now.Add(2300 * time.Millisecond)
	s := h.screen()
	f := spin.Frame(h.now)
	for _, want := range []string{" 1 orders " + f + " ", f + " 2.3s · esc: cancel", f + " loading… 2.3s (esc: cancel)"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}
	h.keys("esc")
	h.send(spinMsg{})
	if ticks != 2 {
		t.Fatalf("the spinner stops with the query: %d ticks", ticks)
	}
	if s := h.screen(); strings.Contains(s, "esc: cancel") || strings.Contains(s, f) {
		t.Fatalf("spinner left on screen:\n%s", s)
	}
}

// A query that fails to load must not leave the previous documents on
// screen (and copyable) under it; a failed next page keeps the current one.
func TestFailedLoadDropsOldDocs(t *testing.T) {
	h := newHarness(t)
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	b := h.m.curBuf()
	h.src.findErr = errors.New("lost connection")
	h.keys("ctrl+f")
	if len(b.Docs) == 0 {
		t.Fatalf("a failed next page must keep the current documents")
	}
	h.run(h.m.applyQuery(b, `{status: "paid"}`, ""))
	if b.Query != `{status: "paid"}` || len(b.Docs) != 0 {
		t.Fatalf("failed query: query=%s docs=%d", b.Query, len(b.Docs))
	}
	h.clip = ""
	h.keys("y", "y")
	if h.clip != "" {
		t.Fatalf("a document of the old result was copied: %q", h.clip)
	}
	if s := h.screen(); !strings.Contains(s, "lost connection") {
		t.Fatalf("the error must be shown:\n%s", s)
	}
}
