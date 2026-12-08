//go:build big

package app

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/testdb"
)

// go test -tags big ./internal/ui/app -run TestBigPagingSpeed
func TestBigPagingSpeed(t *testing.T) {
	h, env := realHarness(t)
	h.wait = 30 * time.Second
	testdb.SeedBig(t, env.Client.Database(env.DB), 3_000_000)
	h.run(h.m.loadColls("local"))
	h.run(h.m.openColl("local", env.DB, "bigcoll", false, ""))
	b := h.m.curBuf()
	check := func(label string, move pageMove) {
		start := time.Now()
		h.run(h.m.loadPage(b, move))
		took := time.Since(start)
		if took > 200*time.Millisecond || b.Elapsed > 200*time.Millisecond {
			t.Errorf("%s took %v (query %v)", label, took, b.Elapsed)
		}
		t.Logf("%-8s %v (query %v) first seq=%v", label, took.Round(time.Millisecond), b.Elapsed.Round(time.Millisecond), b.Docs[0].Lookup("seq"))
	}
	check("first", moveFirst)
	for i := 0; i < 5; i++ {
		check("next", moveNext)
	}
	check("last", moveLast)
	check("prev", movePrev)
	check("first", moveFirst)
	// sorted by a non-unique field with a {status: 1, _id: 1} index
	env.CreateIndex(t, "bigcoll", bson.D{{Key: "status", Value: 1}, {Key: "_id", Value: 1}})
	b.SortKeys = []filter.SortKey{{Field: "status"}}
	check("status", moveFirst)
	for i := 0; i < 3; i++ {
		check("next", moveNext)
	}
	check("last", moveLast)
	check("prev", movePrev)
}
