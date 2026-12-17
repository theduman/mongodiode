package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/readonly"
)

// indexSource has one index of every kind the view explains.
type indexSource struct {
	fakeSource
	err error
}

func (s *indexSource) Indexes(context.Context, string, string) ([]readonly.IndexInfo, error) {
	if s.err != nil {
		return nil, s.err
	}
	key := func(f string) []readonly.IndexKey { return []readonly.IndexKey{{Field: f, Dir: "1"}} }
	month, zero := int64(2592000), int64(0)
	raw, _ := bson.Marshal(bson.D{
		{Key: "sparse", Value: true},
		{Key: "partialFilterExpression", Value: bson.D{{Key: "status", Value: "active"}, {Key: "n", Value: bson.D{{Key: "$gt", Value: 5}}}}},
		{Key: "newOption", Value: bson.A{1, "x"}},
	})
	opts, _ := bson.Raw(raw).Elements()
	return []readonly.IndexInfo{
		{Name: "_id_", Keys: key("_id")},
		{Name: "createdAt_1", Keys: key("createdAt"), TTL: &month},
		{Name: "expiresAt_1", Keys: key("expiresAt"), TTL: &zero, Unique: true},
		{Name: "status_1", Keys: key("status"), Options: opts},
	}, nil
}

func indexHarness(t *testing.T, err error) (*harness, *Buffer) {
	h := newHarness(t)
	h.m.sources["fake"] = &indexSource{err: err}
	h.run(h.m.openColl("fake", "shop", "orders", false, ""))
	h.keys("g", "i")
	b := h.m.curBuf()
	if b.View != viewIndexes {
		t.Fatalf("gi should open the Indexes view: %v", b.View)
	}
	return h, b
}

func TestIndexesView(t *testing.T) {
	h, b := indexHarness(t, nil)
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	s := h.screen()
	for _, want := range []string{
		"⚡ createdAt_1", "{ createdAt: 1 }",
		"documents are deleted 30 days after createdAt (expireAfterSeconds: 2592000)",
		"documents are deleted at the time in expiresAt (expireAfterSeconds: 0)",
		`{status: "active", n: {$gt: 5}}`, "Sparse", "newOption", `[1, "x"]`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}

	// a small window scrolls to the last line, and / finds and shows a match
	h.send(tea.WindowSizeMsg{Width: 100, Height: 14})
	h.keys("G")
	if s := h.screen(); !strings.Contains(s, "newOption") {
		t.Errorf("G should show the last line:\n%s", s)
	}
	h.keys("g", "g", "/")
	h.typeText("partial")
	h.keys("enter")
	if s := h.screen(); b.ixHit == 0 || !strings.Contains(s, "Partial filter") || !strings.Contains(s, "[1/1]") {
		t.Errorf("search: hit=%d\n%s", b.ixHit, s)
	}

	// the switcher opens it with the mouse, and shows no page buttons there
	b.View = viewJSON
	items, _ := h.m.switcherLayout(b, h.m.mainRect().w)
	for _, it := range items {
		if it.what == "indexes" {
			h.click(h.m.mainRect().x+it.x0+1, h.m.mainRect().y+2)
		}
	}
	if b.View != viewIndexes || strings.Contains(h.screen(), "◀") {
		t.Errorf("click on Indexes: view=%v", b.View)
	}
	h.keys(":")
	h.typeText("json")
	h.keys("enter", ":")
	h.typeText("indexes")
	h.keys("enter")
	if b.View != viewIndexes {
		t.Errorf(":indexes: view=%v", b.View)
	}
}

func TestIndexesViewShowsTheError(t *testing.T) {
	h, _ := indexHarness(t, errors.New("not authorized"))
	if s := h.screen(); !strings.Contains(s, "cannot list indexes: not authorized") {
		t.Errorf("error expected:\n%s", s)
	}
}

// The sidebar marks TTL and unique indexes; enter on one shows the details.
func TestSidebarIndexDetails(t *testing.T) {
	h, _ := indexHarness(t, nil)
	h.m.expanded[dbKey("fake", "shop")] = true
	h.m.expanded[collKey("fake", "shop", "orders")] = true
	tags := map[string]string{}
	for i, n := range h.m.sideNodes() {
		if n.kind == nodeIndex {
			tags[n.label] = n.tag
			h.m.sideCursor = i
		}
	}
	if tags["⚡ createdAt"] != "TTL" || tags["⚡ expiresAt"] != "unique TTL" || tags["⚡ status"] != "" {
		t.Errorf("tags: %v", tags)
	}
	h.m.focusSide = true
	h.keys("enter")
	if p, ok := h.m.popup.(*textPopup); !ok || !strings.Contains(h.screen(), "30 days after createdAt") {
		t.Errorf("index details popup expected: %+v", p)
	}
}

func TestHumanSeconds(t *testing.T) {
	for s, want := range map[int64]string{1: "1 second", 90: "90 seconds", 60: "1 minute", 7200: "2 hours", 86400: "1 day", 90000: "25 hours"} {
		if got := humanSeconds(s); got != want {
			t.Errorf("%d: %q, want %q", s, got, want)
		}
	}
}
