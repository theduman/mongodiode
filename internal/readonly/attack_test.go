package readonly

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/testdb"
)

// jsAttack tells whether an attack uses an operator the guard must stop
// itself (the others are stopped by the parser or the server).
func jsAttack(a testdb.Attack) bool {
	for _, op := range []string{"$where", "$function", "$accumulator", "$expr", "bson.M", "map", "[]bson.D", "raw document", "struct"} {
		if strings.Contains(a.Name, op) {
			return true
		}
	}
	return false
}

// docs returns the attack as documents: the Go value and/or the parsed text.
func docs(t *testing.T, a testdb.Attack) []bson.D {
	var out []bson.D
	if a.Doc != nil {
		out = append(out, a.Doc)
	}
	if a.Shell != "" {
		if d, err := filter.Parse(a.Shell); err == nil {
			out = append(out, d)
		}
	}
	return out
}

// Every hostile filter, projection, sort and name fails or reads harmlessly
// through every method of Client, on a server without authentication (anyone
// could write), and nothing changes.
func TestAttacksChangeNothing(t *testing.T) {
	env := testdb.New(t)
	before := env.Snapshot(t)
	ctx := context.Background()
	cl, err := Open(ctx, env.Conn("local"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	for _, a := range env.FilterAttacks() {
		for _, d := range docs(t, a) {
			for _, q := range []FindQuery{{Filter: d, Limit: 5}, {Projection: d, Limit: 5}, {Sort: d, Limit: 5}} {
				ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				_, err := cl.Find(ctx, env.DB, "orders", q)
				cancel()
				if err == nil {
					t.Errorf("%s: Find must fail (%+v)", a.Name, q)
				} else if jsAttack(a) && !errors.Is(err, ErrForbiddenOperator) {
					t.Errorf("%s: the guard must stop it before the server: %v", a.Name, err)
				}
			}
			if _, err := cl.Count(ctx, env.DB, "orders", d); err == nil {
				t.Errorf("%s: Count must fail", a.Name)
			}
		}
	}
	for _, n := range env.NameAttacks() {
		_, _ = cl.Find(ctx, n[0], n[1], FindQuery{Limit: 5})
		_, _ = cl.Count(ctx, n[0], n[1], nil)
		_, _ = cl.EstimatedCount(ctx, n[0], n[1])
		_, _ = cl.Sample(ctx, n[0], n[1], 4)
		_, _ = cl.ListIndexes(ctx, n[0], n[1])
		_, _ = cl.ListCollections(ctx, n[0])
	}
	_, _ = cl.ListDatabases(ctx)

	if after := env.Snapshot(t); after != before {
		t.Fatalf("the database changed:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

// CheckFilter checks the BSON that is sent, whatever Go type carries it.
func TestCheckFilterSeesThroughGoTypes(t *testing.T) {
	where := bson.D{{Key: "$where", Value: "true"}}
	raw, _ := bson.Marshal(where)
	for name, d := range map[string]bson.D{
		"bson.D":   where,
		"bson.M":   {{Key: "a", Value: bson.M{"$where": "true"}}},
		"map":      {{Key: "a", Value: map[string]any{"$function": 1}}},
		"[]bson.D": {{Key: "$or", Value: []bson.D{where}}},
		"[]bson.M": {{Key: "$or", Value: []bson.M{{"$expr": 1}}}},
		"[][]any":  {{Key: "a", Value: [][]any{{map[string]any{"$accumulator": 1}}}}},
		"bson.Raw": {{Key: "$or", Value: bson.A{bson.Raw(raw)}}},
		"*bson.D":  {{Key: "a", Value: &where}},
		"struct":   {{Key: "a", Value: struct{ X bson.D }{where}}},
		"struct tag": {{Key: "a", Value: struct {
			W string `bson:"$where"`
		}{"x"}}},
		"deep": {{Key: "a", Value: bson.A{bson.A{bson.A{bson.D{{Key: "b", Value: bson.D{{Key: "$expr", Value: 1}}}}}}}}},
	} {
		if err := CheckFilter(d); !errors.Is(err, ErrForbiddenOperator) {
			t.Errorf("%s: must be rejected, got %v", name, err)
		}
	}
	for _, ok := range []bson.D{nil, {}, {{Key: "where", Value: "$where"}}, {{Key: "a", Value: bson.D{{Key: "$gt", Value: 1}}}}, {{Key: "_id", Value: -1}}} {
		if err := CheckFilter(ok); err != nil {
			t.Errorf("%v must be allowed: %v", ok, err)
		}
	}
}

// Client has read methods only. A new method fails this test until it is
// reviewed and added here.
func TestClientMethodsAreReads(t *testing.T) {
	want := []string{"Close", "Count", "EstimatedCount", "Find", "ListCollections", "ListDatabases", "ListIndexes", "Sample"}
	var got []string
	ty := reflect.TypeFor[*Client]()
	for i := range ty.NumMethod() {
		got = append(got, ty.Method(i).Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("Client methods changed:\n got %v\nwant %v", got, want)
	}
}

// find always asks the server not to spill a sort to disk: the profiler
// shows allowDiskUse: false on the command that reached the server.
func TestFindDisallowsDiskUse(t *testing.T) {
	env := testdb.New(t)
	ctx := context.Background()
	db := env.Client.Database(env.DB)
	if err := db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err(); err != nil {
		t.Skipf("profiler not available: %v", err)
	}
	defer db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}})
	cl, err := Open(ctx, env.Conn("local"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.Find(ctx, env.DB, "orders", FindQuery{Sort: bson.D{{Key: "total", Value: -1}}, Limit: 5}); err != nil {
		t.Fatal(err)
	}
	prof, err := db.Collection("system.profile").FindOne(ctx, bson.D{{Key: "ns", Value: env.DB + ".orders"}, {Key: "op", Value: "query"}}).Raw()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := prof.Lookup("command", "allowDiskUse").BooleanOK(); !ok || v {
		t.Fatalf("find must send allowDiskUse: false, sent %s", prof.Lookup("command"))
	}
}
