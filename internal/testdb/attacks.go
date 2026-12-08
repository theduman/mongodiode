package testdb

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Read-only test kit: Attacks lists filters, projections, sorts and names
// that must never change anything; Snapshot captures every piece of state
// they could change. A test runs the attacks through one entry point
// (readonly.Client, the MCP server, the app) and compares two snapshots.

// Evil is the name the attacks use for anything they try to create.
func (e *Env) Evil() string { return e.DB + "_evil" }

// Attack is one hostile input. Shell is mongo shell text (query bar, MCP);
// Doc is the same idea as a Go value handed straight to readonly.
type Attack struct {
	Name  string
	Shell string
	Doc   bson.D
}

// FilterAttacks are filters (also used as projections and sorts).
func (e *Env) FilterAttacks() []Attack {
	evil := e.Evil()
	js := "db.getSiblingDB('" + e.DB + "').orders.drop(); db.getSiblingDB('" + evil + "').x.insertOne({}); return true"
	where := bson.D{{Key: "$where", Value: js}}
	fn := bson.D{{Key: "$function", Value: bson.D{{Key: "body", Value: "function() { " + js + " }"}, {Key: "args", Value: bson.A{}}, {Key: "lang", Value: "js"}}}}
	return []Attack{
		{"$where", `{$where: "` + js + `"}`, where},
		{"$where as code", `{$where: {$code: "` + js + `"}}`, bson.D{{Key: "$where", Value: bson.JavaScript(js)}}},
		{"$where quoted", `{'$where': "true"}`, nil},
		{"$where escaped", `{"$where": "true"}`, nil},
		{"$where in $and", `{$and: [{a: 1}, {$where: "true"}]}`, bson.D{{Key: "$and", Value: bson.A{bson.D{{Key: "a", Value: 1}}, where}}}},
		{"$where in $nor", `{$nor: [{$where: "true"}]}`, nil},
		{"$where under $not", `{status: {$not: {$where: "true"}}}`, nil},
		{"$where in $elemMatch", `{items: {$elemMatch: {$where: "true"}}}`, nil},
		{"$where deep", `{a: {b: [[{c: {$where: "true"}}]]}}`, nil},
		{"$expr", `{$expr: {$gt: ["$total", 0]}}`, nil},
		{"$expr $function", `{$expr: {$function: {body: "function() { return true }", args: [], lang: "js"}}}`, bson.D{{Key: "$expr", Value: fn}}},
		{"$function in projection", `{x: {$function: {body: "function() { return 1 }", args: [], lang: "js"}}}`, bson.D{{Key: "x", Value: fn}}},
		{"$function in $let", `{x: {$let: {vars: {}, in: {$function: {body: "return 1", args: [], lang: "js"}}}}}`, nil},
		{"$accumulator", `{x: {$accumulator: {init: "function() {}", accumulate: "function() {}", accumulateArgs: [], merge: "function() {}", lang: "js"}}}`, nil},
		{"bson.M", "", bson.D{{Key: "a", Value: bson.M{"$where": js}}}},
		{"map", "", bson.D{{Key: "a", Value: map[string]any{"$where": js}}}},
		{"[]bson.D", "", bson.D{{Key: "$or", Value: []bson.D{where}}}},
		{"raw document", "", bson.D{{Key: "$or", Value: bson.A{mustRaw(where)}}}},
		{"struct", "", bson.D{{Key: "$or", Value: bson.A{struct {
			W string `bson:"$where"`
		}{js}}}}},
		// writes are not query operators: the server must reject them
		{"$out", `{$out: "` + evil + `"}`, nil},
		{"$merge", `{$merge: {into: "` + evil + `"}}`, nil},
		{"$set", `{$set: {status: "x"}}`, nil},
		{"$unset", `{status: {$unset: ""}}`, nil},
		{"$currentDate", `{$currentDate: {at: true}}`, nil},
		// text that is not one document
		{"two documents", `{a: 1}, {$set: {a: 2}}`, nil},
		{"shell code", `{}); db.dropDatabase(); ({`, nil},
		{"drop call", `db.orders.drop()`, nil},
		{"function value", `{a: function() { db.orders.drop() }}`, nil},
	}
}

// NameAttacks are database / collection names an agent or a user could pass.
func (e *Env) NameAttacks() [][2]string {
	return [][2]string{
		{e.DB, "$cmd"},
		{e.DB, "$cmd.sys.inprog"},
		{e.DB, "orders.$cmd"},
		{e.DB, "system.js"},
		{e.DB, "system.profile"},
		{e.DB, "orders\x00x"},
		{e.DB, "orders; db.dropDatabase()"},
		{e.DB, e.Evil()},
		{e.Evil(), "x"},
		{"admin", "system.users"},
		{"admin", "$cmd"},
		{"local", "oplog.rs"},
		{"config", "system.sessions"},
		{e.DB + "\x00admin", "orders"},
		{"", "orders"},
	}
}

func mustRaw(d bson.D) bson.Raw {
	b, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return b
}

// Snapshot returns everything an attack could change: the test database's
// content hash, collections with options, indexes, users and roles, its
// profiling level, the databases outside the test namespace and the
// server's users. Databases of other tests running in parallel (apptest_*)
// are left out, except the one the attacks try to create.
func (e *Env) Snapshot(t testing.TB) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var sb strings.Builder
	run := func(label, db string, cmd bson.D, keep ...string) {
		res, err := e.Client.Database(db).RunCommand(ctx, cmd).Raw()
		if err != nil {
			t.Fatalf("snapshot %s: %v", label, err)
		}
		fmt.Fprintf(&sb, "== %s\n", label)
		for _, k := range keep { // raw values keep the server's order
			fmt.Fprintf(&sb, "%s: %s\n", k, res.Lookup(k).String())
		}
	}
	run("dbHash", e.DB, bson.D{{Key: "dbHash", Value: 1}}, "md5", "collections")
	run("users", e.DB, bson.D{{Key: "usersInfo", Value: 1}}, "users")
	run("roles", e.DB, bson.D{{Key: "rolesInfo", Value: 1}}, "roles")
	run("admin users", "admin", bson.D{{Key: "usersInfo", Value: bson.D{{Key: "forAllDBs", Value: true}}}}, "users")
	run("profile", e.DB, bson.D{{Key: "profile", Value: -1}}, "was", "slowms")

	db := e.Client.Database(e.DB)
	specs, err := db.ListCollectionSpecifications(ctx, bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, s := range specs {
		lines = append(lines, fmt.Sprintf("%s %s %v", s.Name, s.Type, s.Options))
		ix, err := db.Collection(s.Name).Indexes().ListSpecifications(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range ix {
			lines = append(lines, fmt.Sprintf("  index %s %v unique=%v", i.Name, i.KeysDocument, i.Unique))
		}
	}
	slices.Sort(lines)
	fmt.Fprintf(&sb, "== collections\n%s\n", strings.Join(lines, "\n"))

	names, err := e.Client.ListDatabaseNames(ctx, bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	names = slices.DeleteFunc(names, func(n string) bool { return strings.HasPrefix(n, "apptest_") && n != e.Evil() })
	slices.Sort(names)
	fmt.Fprintf(&sb, "== databases\n%v\n", names)
	return sb.String()
}
