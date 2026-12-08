package app

import (
	"testing"
	"time"

	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
)

// What a user types into the query bar (Query, Projection, Sort) cannot
// change anything: checked against the local Mongo, which has no auth.
func TestQueryBarChangesNothing(t *testing.T) {
	h, env := realHarness(t)
	before := env.Snapshot(t)
	h.run(h.m.openColl("local", env.DB, "orders", false, ""))
	b := h.m.curBuf()
	for _, a := range env.FilterAttacks() {
		if a.Shell == "" {
			continue
		}
		for _, f := range []int{fQuery, fProj, fSort} {
			h.m.drafts = [nFields]string{}
			h.m.drafts[f] = a.Shell
			_, _, err := parseBar(h.m.drafts)
			cmd := h.m.applyDrafts(b)
			if err == nil { // rejected texts only return a status message
				h.run(cmd)
			}
		}
		d, err := filter.Parse(a.Shell)
		if err == nil {
			err = readonly.CheckFilter(d)
		}
		if cmd := h.m.applyQuery(b, a.Shell, ""); err == nil {
			h.run(cmd)
		}
	}
	time.Sleep(time.Second) // let any load the harness stopped waiting for finish
	if after := env.Snapshot(t); after != before {
		t.Fatalf("the database changed:\n--- before\n%s\n--- after\n%s", before, after)
	}
}
