package readonly

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/testdb"
)

func TestStandaloneNoAuth(t *testing.T) {
	env := testdb.New(t)
	ctx := context.Background()
	cl, err := Open(ctx, env.Conn("local"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if cl.Info.Topology != "standalone" {
		t.Errorf("topology: %q", cl.Info.Topology)
	}
	if !cl.Info.NoAuth || !cl.Info.RWUser() {
		t.Errorf("auth-less server must be flagged RW: %+v", cl.Info)
	}
	if !strings.HasPrefix(cl.Info.Version, "8.") {
		t.Errorf("version: %q", cl.Info.Version)
	}

	colls, err := cl.ListCollections(ctx, env.DB)
	if err != nil || len(colls) != 3 {
		t.Fatalf("collections: %v %v", colls, err)
	}
	docs, err := cl.Find(ctx, env.DB, "orders", FindQuery{
		Filter: bson.D{{Key: "status", Value: "paid"}},
		Sort:   bson.D{{Key: "_id", Value: 1}},
		Limit:  50,
	})
	if err != nil || len(docs) != 50 {
		t.Fatalf("find: %d %v", len(docs), err)
	}
	n, err := cl.Count(ctx, env.DB, "orders", bson.D{{Key: "status", Value: "paid"}})
	if err != nil || n != 250 {
		t.Errorf("count: %d %v", n, err)
	}
	est, err := cl.EstimatedCount(ctx, env.DB, "orders")
	if err != nil || est != 1000 {
		t.Errorf("estimated: %d %v", est, err)
	}
	ix, err := cl.ListIndexes(ctx, env.DB, "orders")
	if err != nil || len(ix) != 2 || ix[1].Keys[0].Field != "status" {
		t.Errorf("indexes: %+v %v", ix, err)
	}
	sample, err := cl.Sample(ctx, env.DB, "orders", 200)
	if err != nil || len(sample) != 200 {
		t.Errorf("sample: %d %v", len(sample), err)
	}
	// forbidden operators never reach the server
	_, err = cl.Find(ctx, env.DB, "orders", FindQuery{Filter: bson.D{{Key: "$where", Value: "true"}}, Limit: 1})
	if !errors.Is(err, ErrForbiddenOperator) {
		t.Errorf("$where must be refused: %v", err)
	}
	_, err = cl.Find(ctx, env.DB, "orders", FindQuery{Filter: bson.D{{Key: "$and", Value: bson.A{bson.D{{Key: "x", Value: bson.D{{Key: "$function", Value: 1}}}}}}}, Limit: 1})
	if !errors.Is(err, ErrForbiddenOperator) {
		t.Errorf("nested $function must be refused: %v", err)
	}
	if _, err := cl.Find(ctx, env.DB, "orders", FindQuery{Limit: MaxLimit + 1}); err == nil {
		t.Errorf("limit cap")
	}
	if _, err := cl.adminCommand(ctx, "dropDatabase"); err == nil {
		t.Errorf("non-allowlisted command must be refused")
	}
}

func TestReplicaSetReadsFromSecondaryPreferred(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	srv := testdb.ReplicaSet(t)
	cl, err := Open(context.Background(), config.Connection{Name: "rs", URI: srv.URI, ReadPreference: "secondaryPreferred"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// single-member set: no secondary exists, secondaryPreferred falls back to the primary
	if cl.Info.Topology != "RS rs0 · primary" {
		t.Errorf("topology: %q", cl.Info.Topology)
	}
	docs, err := cl.Find(context.Background(), "apptest_rs", "users", FindQuery{Limit: 10})
	if err != nil || len(docs) != 10 {
		t.Errorf("find on rs: %d %v", len(docs), err)
	}
}

func TestReadRoleUser(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	srv, _, pw := testdb.AuthServer(t)
	ctx := context.Background()
	cl, err := Open(ctx, config.Connection{Name: "auth", URI: srv.URI, ReadPreference: "primary"}, pw)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if cl.Info.RWUser() {
		t.Errorf("read-role user flagged RW: %+v", cl.Info)
	}
	// every read the UI performs must work without a permission error
	if _, err := cl.ListCollections(ctx, "apptest_auth"); err != nil {
		t.Errorf("listCollections: %v", err)
	}
	if _, err := cl.ListIndexes(ctx, "apptest_auth", "orders"); err != nil {
		t.Errorf("listIndexes: %v", err)
	}
	if _, err := cl.Find(ctx, "apptest_auth", "orders", FindQuery{Limit: 5, Sort: bson.D{{Key: "_id", Value: -1}}}); err != nil {
		t.Errorf("find: %v", err)
	}
	if _, err := cl.Count(ctx, "apptest_auth", "orders", bson.D{{Key: "status", Value: "new"}}); err != nil {
		t.Errorf("count: %v", err)
	}
	if _, err := cl.EstimatedCount(ctx, "apptest_auth", "orders"); err != nil {
		t.Errorf("estimated: %v", err)
	}
	if _, err := cl.Sample(ctx, "apptest_auth", "users", 50); err != nil {
		t.Errorf("sample: %v", err)
	}
	// wrong password fails cleanly
	if _, err := Open(ctx, config.Connection{Name: "auth", URI: srv.URI, ReadPreference: "primary"}, "wrong"); err == nil {
		t.Errorf("wrong password should fail")
	}
}

func TestWritePrivilegesParse(t *testing.T) {
	doc, _ := bson.Marshal(bson.D{{Key: "authInfo", Value: bson.D{
		{Key: "authenticatedUsers", Value: bson.A{bson.D{{Key: "user", Value: "u"}}}},
		{Key: "authenticatedUserPrivileges", Value: bson.A{
			bson.D{{Key: "actions", Value: bson.A{"find", "listCollections"}}},
			bson.D{{Key: "actions", Value: bson.A{"insert", "find", "remove"}}},
		}},
	}}})
	privs, noAuth := writePrivileges(doc)
	if noAuth || strings.Join(privs, ",") != "insert,remove" {
		t.Errorf("%v %v", privs, noAuth)
	}
}

// The app cancels a running find by cancelling its context. The driver then
// closes the connection, and the server kills the operation of a client that
// went away; this test pins that behaviour (mysql needs KILL QUERY instead).
func TestCancelStopsServerOperation(t *testing.T) {
	env := testdb.New(t)
	cl, err := Open(context.Background(), env.Conn("local"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	running := func() int {
		var res bson.M
		if err := cl.c.Database("admin").RunCommand(context.Background(), bson.D{{Key: "currentOp", Value: 1}}).Decode(&res); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, op := range res["inprog"].(bson.A) {
			if d, ok := op.(bson.D); ok {
				for _, e := range d {
					if e.Key == "ns" && e.Value == env.DB+".orders" {
						n++
					}
				}
			}
		}
		return n
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		// $where is blocked by the guard, so use the raw collection: a slow scan
		cur, err := cl.c.Database(env.DB).Collection("orders").Find(ctx, bson.D{{Key: "$where", Value: "sleep(100); return true"}})
		if err == nil {
			for cur.Next(ctx) {
			}
			err = cur.Err()
		}
		done <- err
	}()
	time.Sleep(700 * time.Millisecond)
	if running() == 0 {
		t.Fatal("the slow find should be running")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for running() > 0 {
		if time.Now().After(deadline) {
			t.Fatal("the server did not stop the cancelled find")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
