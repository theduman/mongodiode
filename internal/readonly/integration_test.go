package readonly

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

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
	// every option of an index comes through, also those the driver's
	// IndexSpecification leaves out
	if _, err := env.Client.Database(env.DB).Collection("ixopts").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "createdAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(2592000)},
		{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: "active", Value: true}}).SetCollation(&options.Collation{Locale: "tr"})},
		{Keys: bson.D{{Key: "a", Value: -1}}, Options: options.Index().SetSparse(true).SetHidden(true)},
	}); err != nil {
		t.Fatal(err)
	}
	ix, err = cl.ListIndexes(ctx, env.DB, "ixopts")
	if err != nil || len(ix) != 4 {
		t.Fatalf("indexes with options: %+v %v", ix, err)
	}
	if ix[0].TTL != nil || ix[0].Unique || len(ix[0].Options) != 0 {
		t.Errorf("_id_: %+v", ix[0])
	}
	if ix[1].TTL == nil || *ix[1].TTL != 2592000 {
		t.Errorf("TTL index: %+v", ix[1])
	}
	opts := func(i int) string {
		var ks []string
		for _, o := range ix[i].Options {
			ks = append(ks, o.Key())
		}
		slices.Sort(ks)
		return strings.Join(ks, " ")
	}
	if !ix[2].Unique || opts(2) != "collation partialFilterExpression" || opts(3) != "hidden sparse" {
		t.Errorf("options: unique=%v %q %q", ix[2].Unique, opts(2), opts(3))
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

// tlsAllowInvalidHostnames=true checks the certificate against the CA but not
// the host name (the Go driver ignores the option, so mongodiode does it).
func TestTLSAllowInvalidHostnames(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	srv := testdb.TLSServer(t)
	ctx := context.Background()
	open := func(uri, caFile string) error {
		cl, err := Open(ctx, config.Connection{Name: "tls", URI: uri, CAFile: caFile, ReadPreference: "primary"}, "")
		if err == nil {
			defer cl.Close()
			if !cl.Info.TLS {
				t.Errorf("%s: connection should be TLS", uri)
			}
		}
		return err
	}
	tlsURI := srv.URI + "&tls=true"

	// right CA, via caFile or tlsCAFile: connects
	if err := open(tlsURI+"&tlsAllowInvalidHostnames=true", srv.CAFile); err != nil {
		t.Errorf("caFile + tlsAllowInvalidHostnames must connect: %v", err)
	}
	if err := open(tlsURI+"&tlsCAFile="+srv.CAFile+"&tlsAllowInvalidHostnames=true", ""); err != nil {
		t.Errorf("tlsCAFile + tlsAllowInvalidHostnames must connect: %v", err)
	}
	// option names are case-insensitive in MongoDB URIs
	if err := open(tlsURI+"&tlsallowinvalidhostnames=true", srv.CAFile); err != nil {
		t.Errorf("lower-case option must work too: %v", err)
	}

	// without the option the host name is checked and does not match
	if err := open(tlsURI, srv.CAFile); err == nil {
		t.Errorf("host name must be checked without tlsAllowInvalidHostnames")
	}
	// wrong CA: refused
	if err := open(tlsURI+"&tlsAllowInvalidHostnames=true", testdb.OtherCAFile(t)); err == nil {
		t.Errorf("a certificate from another CA must be refused")
	} else if !strings.Contains(err.Error(), "certificate") {
		t.Errorf("expected certificate error, got %v", err)
	}
	// no CA at all: refused before connecting (system CAs without a host
	// name check would accept any public certificate)
	if err := open(tlsURI+"&tlsAllowInvalidHostnames=true", ""); err == nil || !strings.Contains(err.Error(), "CA") {
		t.Errorf("tlsAllowInvalidHostnames without a CA file must fail, got %v", err)
	}
	// together with tlsInsecure: refused, as in other MongoDB drivers
	if err := open(tlsURI+"&tlsAllowInvalidHostnames=true&tlsInsecure=true", srv.CAFile); err == nil {
		t.Errorf("tlsAllowInvalidHostnames with tlsInsecure must fail")
	}
}

// The Go driver ignores tlsAllowInvalidCertificates (the certificate is still
// checked); mongodiode refuses it with a clear message instead of a
// confusing certificate error. Fails before connecting: no server needed.
func TestTLSAllowInvalidCertificatesRefused(t *testing.T) {
	for _, uri := range []string{
		"mongodb://127.0.0.1:1/?tls=true&tlsAllowInvalidCertificates=true",
		"mongodb://127.0.0.1:1/?tls=true&tlsallowinvalidcertificates=true",
	} {
		_, err := Open(context.Background(), config.Connection{Name: "x", URI: uri, ReadPreference: "primary"}, "")
		if err == nil || !strings.Contains(err.Error(), "tlsAllowInvalidCertificates") {
			t.Errorf("%s: want an error naming tlsAllowInvalidCertificates, got %v", uri, err)
		}
	}
}

// A readPreference in the URI wins over the connection's mode and keeps its
// tags and maxStalenessSeconds; without one the connection's mode is used.
func TestReadPreferenceFromURI(t *testing.T) {
	env := testdb.New(t)
	sep := "?"
	if strings.Contains(env.URI, "?") {
		sep = "&"
	}
	c := env.Conn("local")
	c.URI += sep + "readPreference=nearest&readPreferenceTags=dc:east&maxStalenessSeconds=120"
	cl, err := Open(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	st, _ := cl.rp.MaxStaleness()
	if cl.Info.ReadPref != "nearest" || st != 120*time.Second || len(cl.rp.TagSets()) != 1 {
		t.Errorf("read preference from the uri: %s, %v, %v", cl.Info.ReadPref, st, cl.rp.TagSets())
	}
	cl2, err := Open(context.Background(), env.Conn("local"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl2.Close()
	if cl2.Info.ReadPref != "secondaryPreferred" {
		t.Errorf("connection mode: %s", cl2.Info.ReadPref)
	}
}
