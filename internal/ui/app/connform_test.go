package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/theduman/mongodiode/internal/config"
)

func TestConnFormEditDatabaseScope(t *testing.T) {
	h := newHarness(t)
	h.src.twoDBs = true
	h.keys("space", "r")
	if n := len(h.m.colls["fake"]); n != 3 {
		t.Fatalf("no scope: want 3 collections, got %d", n)
	}
	h.keys(":")
	h.typeText("e orders")
	h.keys("enter")

	h.keys("space", "c", "ctrl+e")
	f, ok := h.m.popup.(*connForm)
	if !ok || f.orig != "fake" || f.value(ffURI) != "mongodb://127.0.0.1:27017" || f.value(ffReadPref) != "secondaryPreferred" {
		t.Fatalf("form: %#v", h.m.popup)
	}
	if s := h.screen(); !strings.Contains(s, "Edit connection — fake") {
		t.Fatalf("screen:\n%s", s)
	}
	for f.focus != ffDatabase {
		h.keys("down")
	}
	h.keys("enter")
	pp, ok := h.m.popup.(*pickerPopup)
	if !ok || pp.kind != pkFormDB || pp.p.Count() != 3 {
		t.Fatalf("db picker: %#v", h.m.popup)
	}
	if last := h.dialed[len(h.dialed)-1]; last.Database != "" || last.Name != "fake" {
		t.Fatalf("listing must connect without a database: %+v", last)
	}
	h.typeText("shop")
	h.keys("enter")
	if h.m.popup != f || f.value(ffDatabase) != "shop" {
		t.Fatalf("back to form with shop: %#v %q", h.m.popup, f.value(ffDatabase))
	}
	listed := h.src.listedDBs
	h.keys("enter") // save
	if h.m.popup != nil {
		t.Fatalf("form still open: %s", f.err)
	}
	if len(h.store.saved) != 1 || h.store.saved[0].Database != "shop" {
		t.Fatalf("saved: %+v", h.store.saved)
	}
	if len(h.m.buffers) != 0 {
		t.Fatal("buffers of the edited connection must be closed")
	}
	// reconnected: only shop is listed (without listDatabases) and selectable
	if h.m.active != "fake" || len(h.m.dbs["fake"]) != 1 || len(h.m.colls["fake"]) != 2 {
		t.Fatalf("scope: dbs=%v colls=%v", h.m.dbs["fake"], h.m.colls["fake"])
	}
	if h.src.listedDBs != listed {
		t.Fatal("a scoped connection must not call listDatabases")
	}
	h.keys("space", "space")
	if pp := h.m.popup.(*pickerPopup); pp.p.Count() != 2 {
		t.Fatalf("collection picker must only offer shop, got %d", pp.p.Count())
	}
	h.keys("esc")
	if s := h.screen(); !strings.Contains(s, "fake · shop") || strings.Contains(s, "crm") {
		t.Fatalf("sidebar:\n%s", s)
	}
	h.keys(":")
	h.typeText("e leads")
	h.keys("enter")
	if len(h.m.buffers) != 0 {
		t.Fatalf(":e outside the database must fail: %q", h.m.msg)
	}
}

func TestConnFormNewAndRename(t *testing.T) {
	h := newHarness(t)
	h.store.passwords["fake"] = "old"

	h.keys("space", "c", "ctrl+a")
	f := h.m.popup.(*connForm)
	h.typeText("prod")
	h.keys("tab")
	h.typeText("db.example.com:27017")
	h.keys("tab")
	h.typeText("s3cret")
	h.keys("enter")
	if h.m.popup != f || !strings.Contains(f.err, "needs a user") {
		t.Fatalf("password without a user must be refused: %q", f.err)
	}
	if s := h.screen(); strings.Contains(s, "s3cret") || !strings.Contains(s, "••••••") {
		t.Fatalf("password must be masked:\n%s", s)
	}
	h.keys("shift+tab")
	f.fields[ffURI].in.SetValue("mongodb://reader@db.example.com:27017/?tls=true")
	h.keys("ctrl+s")
	if h.m.popup != nil {
		t.Fatalf("not saved: %s", f.err)
	}
	if len(h.store.saved) != 2 || h.store.saved[1].Name != "prod" || h.store.saved[1].ReadPreference != "secondaryPreferred" {
		t.Fatalf("saved: %+v", h.store.saved)
	}
	if h.store.passwords["prod"] != "s3cret" {
		t.Fatalf("password: %v", h.store.passwords)
	}

	// an invalid URI is refused and the form stays open
	h.keys("space", "c", "ctrl+a")
	f = h.m.popup.(*connForm)
	h.typeText("x")
	f.fields[ffURI].in.SetValue("localhost:27017")
	h.keys("enter")
	if h.m.popup != f || !strings.Contains(f.err, "uri") {
		t.Fatalf("bad uri: popup=%T err=%q", h.m.popup, f.err)
	}
	h.keys("esc", "esc")

	// rename moves the saved password
	h.keys("space", "c")
	pp := h.m.popup.(*pickerPopup)
	for it, _ := pp.p.Selected(); it.Value != "fake"; it, _ = pp.p.Selected() {
		pp.p.Move(1)
	}
	h.keys("ctrl+e")
	f = h.m.popup.(*connForm)
	f.fields[ffName].in.SetValue("local")
	h.keys("enter")
	if h.m.popup != nil {
		t.Fatalf("rename not saved: %s", f.err)
	}
	if h.store.passwords["local"] != "old" || h.store.passwords["fake"] != "" {
		t.Fatalf("password not moved: %v", h.store.passwords)
	}
	if _, ok := h.m.sources["fake"]; ok || h.m.active != "local" {
		t.Fatalf("old connection must be dropped, active=%q", h.m.active)
	}
}

func TestCancelRunningQuery(t *testing.T) {
	h := newHarness(t)
	h.src.est = 5000 // full pages
	h.src.stopped = make(chan struct{}, 4)
	h.keys(":")
	h.typeText("e orders")
	h.keys("enter")
	b := h.m.curBuf()
	b.View = viewTable // s sorts by the table column
	if len(b.Docs) != DefaultLimit {
		t.Fatalf("docs: %d", len(b.Docs))
	}
	first := b.Docs[0]
	waitStop := func(what string) {
		t.Helper()
		select {
		case <-h.src.stopped:
		case <-time.After(time.Second):
			t.Fatalf("%s: context was not cancelled", what)
		}
	}

	// a page move that never finishes: esc stops it and keeps the page
	h.src.block = true
	h.keys("ctrl+f")
	if !b.Loading || !strings.Contains(h.screen(), "esc: cancel") {
		t.Fatalf("should be running:\n%s", h.screen())
	}
	h.keys("esc")
	waitStop("page")
	if b.Loading || b.Err != nil || len(b.Docs) != DefaultLimit || string(b.Docs[0]) != string(first) {
		t.Fatalf("page cancel must keep the page: loading=%v err=%v", b.Loading, b.Err)
	}
	if !strings.Contains(h.screen(), "query cancelled") {
		t.Fatalf("screen:\n%s", h.screen())
	}

	// a new sort (first page) that is cancelled leaves an empty grid; r reruns it
	h.keys("s")
	h.keys("esc")
	waitStop("sort")
	if b.Err != errCancelled || len(b.Docs) != 0 || len(b.SortKeys) != 1 {
		t.Fatalf("sort cancel: err=%v docs=%d sort=%v", b.Err, len(b.Docs), b.SortKeys)
	}
	h.src.block = false
	h.keys("r")
	if b.Err != nil || len(b.Docs) != DefaultLimit {
		t.Fatalf("rerun: err=%v docs=%d", b.Err, len(b.Docs))
	}
	if q := h.src.finds[len(h.src.finds)-1]; fmt.Sprint(q.Sort) != `{"_id":{"$numberInt":"-1"}}` {
		t.Fatalf("rerun must use the new sort (_id desc): %v", q.Sort)
	}

	// ctrl+c cancels a running count instead of quitting
	h.src.block = true
	h.keys("g", "C")
	_, cmd := h.m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Fatal("ctrl+c quit instead of cancelling the count")
		}
	}
	waitStop("count")
	if len(b.Docs) != DefaultLimit || b.Err != nil {
		t.Fatalf("count cancel must keep the page: err=%v", b.Err)
	}
	h.keys("ctrl+c") // asks first
	_, cmd = h.m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+c must quit when idle")
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal("ctrl+c must quit when idle")
	}
}

func TestPasteIntoFieldsAndPickers(t *testing.T) {
	h := newHarness(t)
	// form: a URI copied with a trailing newline
	h.keys("space", "c", "ctrl+a")
	f := h.m.popup.(*connForm)
	h.keys("tab")
	f.fields[ffURI].in.SetValue("")
	h.send(tea.PasteMsg{Content: "mongodb://reader@db.example.com:27017/?tls=true\n"})
	if got := f.value(ffURI); got != "mongodb://reader@db.example.com:27017/?tls=true" {
		t.Fatalf("pasted URI: %q", got)
	}
	h.keys("esc", "esc")

	// picker filter
	h.keys("space", "space")
	h.send(tea.PasteMsg{Content: "users"})
	if pp := h.m.popup.(*pickerPopup); pp.p.Query() != "users" || pp.p.Count() != 1 {
		t.Fatalf("picker paste: %q (%d)", pp.p.Query(), pp.p.Count())
	}
	h.keys("enter")

	// query bar: a multi-line filter becomes one line
	h.keys("space", "f")
	h.keys("ctrl+a") // readline: start of field
	h.m.input.SetValue("")
	h.send(tea.PasteMsg{Content: "{\n  name: \"u1\"\n}"})
	if got := h.m.input.String(); got != `{   name: "u1" }` {
		t.Fatalf("query paste: %q", got)
	}
}

// Saving a URI that holds a password works, with a warning.
func TestConnFormWarnsAboutURIPassword(t *testing.T) {
	h := newHarness(t)
	f := newConnForm(config.Connection{Name: "pw", URI: "mongodb://u:s3cret@127.0.0.1:27017"}, "")
	h.m.popup = f
	h.run(h.m.saveForm(f))
	if f.err != "" || !h.m.msgErr || !strings.Contains(h.m.msg, "plain text") || strings.Contains(h.m.msg, "s3cret") {
		t.Fatalf("want a warning: err=%q msg=%q", f.err, h.m.msg)
	}
}

func TestConnFormMCP(t *testing.T) {
	h := newHarness(t)
	h.keys("space", "c", "ctrl+e")
	f := h.m.popup.(*connForm)
	if f.value(ffMCP) != "off" {
		t.Fatalf("MCP starts off: %q", f.value(ffMCP))
	}
	for f.focus != ffMCP {
		h.keys("down")
	}
	h.keys("right", "enter")
	if h.m.popup != nil || len(h.store.saved) != 1 || !h.store.saved[0].MCP {
		t.Fatalf("saved: %+v (%s)", h.store.saved, f.err)
	}
	h.keys("space", "c", "ctrl+e")
	if f := h.m.popup.(*connForm); f.value(ffMCP) != "on" {
		t.Fatalf("edit shows MCP: %q", f.value(ffMCP))
	}
}

func TestConnFormTest(t *testing.T) {
	h := newHarness(t)
	h.keys("space", "c", "ctrl+a")
	f := h.m.popup.(*connForm)
	f.fields[ffName].in.SetValue("new")
	f.fields[ffURI].in.SetValue("mongodb://reader@db.example.com:27017")
	f.fields[ffPassword].in.SetValue("s3cret")
	h.keys("ctrl+t")
	if h.m.popup != f || f.ok != "connected: MongoDB 8.0.0 (standalone)" || len(h.store.saved) != 0 {
		t.Fatalf("test must connect without saving: ok=%q err=%q saved=%+v", f.ok, f.err, h.store.saved)
	}
	if last := h.dialed[len(h.dialed)-1]; last.Name != "new" || last.Password != "s3cret" {
		t.Fatalf("test must use the typed values: %+v", last)
	}
	// the test dials what saving would store: defaults filled in, ~ expanded
	f.fields[ffCAFile].in.SetValue("~/ca.pem")
	h.keys("ctrl+t")
	home, _ := os.UserHomeDir()
	if last := h.dialed[len(h.dialed)-1]; last.CAFile != filepath.Join(home, "ca.pem") || last.ReadPreference == "" {
		t.Fatalf("test must dial the normalized connection: %+v", last)
	}
	if s := h.screen(); !strings.Contains(s, "✓ "+"connected: MongoDB 8.0.0 (standalone)") {
		t.Fatalf("screen:\n%s", s)
	}

	h.dialErr = errors.New("access denied")
	h.keys("ctrl+t")
	if f.ok != "" || f.err != "access denied" || len(h.store.saved) != 0 {
		t.Fatalf("failed test: ok=%q err=%q", f.ok, f.err)
	}
}

func TestConnDelete(t *testing.T) {
	h := newHarness(t)
	h.store.passwords["fake"] = "pw"
	h.keys("space", "c")
	if s := h.screen(); !strings.Contains(s, connPickerHint) {
		t.Fatalf("the key hint must fit in the list:\n%s", s)
	}

	h.keys("ctrl+r") // asks first
	if s := h.screen(); len(h.m.opts.Conns) != 1 || !strings.Contains(s, "ctrl-r again: delete fake") {
		t.Fatalf("first ctrl-r must only ask: conns=%d\n%s", len(h.m.opts.Conns), s)
	}
	h.keys("down", "ctrl+r") // another key cancels: this ctrl-r asks again
	if len(h.m.opts.Conns) != 1 {
		t.Fatal("deleted without confirmation")
	}

	h.keys("ctrl+r")
	if len(h.m.opts.Conns) != 0 || len(h.store.saved) != 0 || len(h.m.sources) != 0 || len(h.m.buffers) != 0 {
		t.Fatalf("not deleted: conns=%+v sources=%d", h.m.opts.Conns, len(h.m.sources))
	}
	if _, ok := h.store.passwords["fake"]; ok {
		t.Fatal("the saved password must be removed")
	}
	if f, ok := h.m.popup.(*connForm); !ok || f.orig != "" {
		t.Fatalf("no connections left: want the new-connection form, got %T", h.m.popup)
	}
}

// A rename whose file save fails must leave the old connection with its
// password and put nothing under the new name.
func TestConnFormRenameSaveFails(t *testing.T) {
	h := newHarness(t)
	h.store.passwords["fake"] = "old"
	h.store.saveErr = errors.New("disk full")
	h.keys("space", "c", "ctrl+e")
	f := h.m.popup.(*connForm)
	f.fields[ffName].in.SetValue("local")
	h.keys("enter")
	if h.m.popup != f || !strings.Contains(f.err, "disk full") {
		t.Fatalf("failed save must keep the form open with the error: err=%q", f.err)
	}
	if h.store.passwords["fake"] != "old" || len(h.store.passwords) != 1 {
		t.Fatalf("password must stay under the old name only: %v", h.store.passwords)
	}

	// a later successful save moves it
	h.store.saveErr = nil
	h.keys("enter")
	if h.m.popup != nil || h.store.passwords["local"] != "old" || len(h.store.passwords) != 1 {
		t.Fatalf("rename: err=%q passwords=%v", f.err, h.store.passwords)
	}
}

// An edited connection whose hosts or user changed must not send its saved
// password to the new target: without a new one it has none.
func TestConnFormNewTargetDropsPassword(t *testing.T) {
	edit := func(h *harness) *connForm {
		h.keys("space", "c", "ctrl+e")
		return h.m.popup.(*connForm)
	}
	const warn = "hosts or user changed: the saved password is not used"

	// only the options or the database changed: the saved password is used
	h := newHarness(t)
	h.store.passwords["fake"] = "old"
	f := edit(h)
	f.fields[ffURI].in.SetValue("mongodb://127.0.0.1:27017/shop?tls=true")
	h.keys("ctrl+t")
	if last := h.dialed[len(h.dialed)-1]; last.NoSavedPassword || last.Name != "fake" {
		t.Fatalf("same target must use the saved password: %+v", last)
	}

	for _, uri := range []string{"mongodb://other.example.com:27017", "mongodb://127.0.0.1:27018", "mongodb://admin@127.0.0.1:27017", "mongodb+srv://127.0.0.1"} {
		h := newHarness(t)
		h.store.passwords["fake"] = "old"
		f := edit(h)
		f.fields[ffURI].in.SetValue(uri)
		if s := h.screen(); !strings.Contains(s, warn) {
			t.Fatalf("%s: the form must say the password is not used:\n%s", uri, s)
		}
		h.keys("ctrl+t")
		if last := h.dialed[len(h.dialed)-1]; !last.NoSavedPassword || last.Password != "" {
			t.Fatalf("%s: test must not use the saved password: %+v", uri, last)
		}
		h.keys("enter")
		if h.m.popup != nil || len(h.store.passwords) != 0 {
			t.Fatalf("%s: saving must drop the old password: err=%q %v", uri, f.err, h.store.passwords)
		}
	}

	// a new password for the new target is saved, and no warning shows
	h = newHarness(t)
	h.store.passwords["fake"] = "old"
	f = edit(h)
	f.fields[ffURI].in.SetValue("mongodb://reader@other.example.com:27017")
	f.fields[ffPassword].in.SetValue("new")
	if s := h.screen(); strings.Contains(s, warn) {
		t.Fatalf("a typed password must not warn:\n%s", s)
	}
	h.keys("enter")
	if h.store.passwords["fake"] != "new" {
		t.Fatalf("new password: err=%q %v", f.err, h.store.passwords)
	}
}

// A new password whose save fails must not stay in the keyring: the old
// connection would keep its old settings but use the new password.
func TestConnFormNewPasswordSaveFails(t *testing.T) {
	for _, old := range []string{"old", ""} {
		h := newHarness(t)
		if old != "" {
			h.store.passwords["fake"] = old
		}
		h.store.saveErr = errors.New("disk full")
		h.keys("space", "c", "ctrl+e")
		f := h.m.popup.(*connForm)
		f.fields[ffURI].in.SetValue("mongodb://reader@127.0.0.1:27017")
		f.fields[ffPassword].in.SetValue("new")
		h.keys("enter")
		if h.m.popup != f || !strings.Contains(f.err, "disk full") {
			t.Fatalf("failed save must keep the form open with the error: err=%q", f.err)
		}
		if pw, ok := h.store.passwords["fake"]; pw != old || ok != (old != "") {
			t.Errorf("old password %q: keyring has %q (%v)", old, pw, ok)
		}
	}
}

// closeSource records whether it was closed.
type closeSource struct {
	*fakeSource
	closed bool
}

func (s *closeSource) Close() error { s.closed = true; return nil }

// A connect still running when the connection is edited belongs to the
// old settings: its late result is closed, not shown under the new ones.
func TestEditWhileConnecting(t *testing.T) {
	oldSrc, newSrc := &closeSource{fakeSource: &fakeSource{}}, &closeSource{fakeSource: &fakeSource{}}
	release := make(chan struct{})
	h := &harness{t: t, now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), store: &fakeStore{passwords: map[string]string{}}}
	h.m = New(Options{
		Conns: []config.Connection{config.Connection{Name: "fake", URI: "mongodb://old.example.com:27017", ReadPreference: "primary"}},
		Connect: func(_ context.Context, c config.Connection) (Source, error) {
			if strings.Contains(c.URI, "old.example.com") {
				<-release
				return oldSrc, nil
			}
			return newSrc, nil
		},
		Store: h.store, Now: func() time.Time { return h.now },
	})
	spinTick = func() tea.Cmd { return nil }
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})

	// start connecting to the old target; its result is held back
	late := make(chan tea.Msg, 4)
	for _, c := range h.m.connect("fake")().(tea.BatchMsg) {
		go func() {
			if msg, ok := c().(connectedMsg); ok {
				late <- msg
			}
		}()
	}
	h.keys("space", "c", "ctrl+e")
	f := h.m.popup.(*connForm)
	f.fields[ffURI].in.SetValue("mongodb://new.example.com:27017")
	h.keys("enter")
	if h.m.sources["fake"] != newSrc {
		t.Fatalf("the edited connection must connect with its new settings: %v", h.m.sources["fake"])
	}
	close(release)
	h.send(<-late)
	if h.m.sources["fake"] != newSrc || !oldSrc.closed || newSrc.closed {
		t.Errorf("late old result: source new=%v, old closed=%v", h.m.sources["fake"] == newSrc, oldSrc.closed)
	}
}
