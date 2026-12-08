package testdb

import (
	"context"
	"os"
	"testing"
)

// TestDemoDB creates or drops apptest_demo for manual/tmux e2e runs:
//
//	MONGODIODE_DEMO=create go test ./internal/testdb -run TestDemoDB -timeout 20m
//	MONGODIODE_DEMO=drop   go test ./internal/testdb -run TestDemoDB
func TestDemoDB(t *testing.T) {
	action := os.Getenv("MONGODIODE_DEMO")
	if action == "" {
		t.Skip("MONGODIODE_DEMO is not set")
	}
	e := New(t) // throw-away env just to get a client
	db := e.Client.Database("apptest_demo")
	_ = db.Drop(context.Background())
	if action == "create" {
		Seed(t, db)
		SeedBig(t, db, 3_000_000)
	}
}
