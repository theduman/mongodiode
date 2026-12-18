package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/testdb"
)

type client struct {
	t  *testing.T
	cs *mcp.ClientSession
}

// start runs the server against the local test Mongo, which has no auth:
// anyone could write, so only the server itself keeps the agent read-only.
func start(t *testing.T, env *testdb.Env, timeout time.Duration) (*Server, *client) {
	t.Helper()
	all := env.Conn("all")
	all.Database = ""
	return startWith(t, func() ([]config.Connection, error) { return []config.Connection{env.Conn("local"), all}, nil }, timeout)
}

func startWith(t *testing.T, conns func() ([]config.Connection, error), timeout time.Duration) (*Server, *client) {
	t.Helper()
	s := New(Options{
		Conns:    conns,
		Password: func(string) (string, error) { return "", nil },
		Timeout:  timeout,
	})
	t.Cleanup(s.Close)
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.MCP().Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return s, &client{t: t, cs: cs}
}

// call returns the tool's text and whether it is an error. out, if not nil,
// receives the JSON output.
func (c *client) call(name string, args map[string]any, out any) (string, bool) {
	c.t.Helper()
	res, err := c.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		c.t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError && out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			c.t.Fatalf("%s: %v\n%s", name, err, text)
		}
	}
	return text, res.IsError
}

func TestToolsAreReadOnly(t *testing.T) {
	env := testdb.New(t)
	_, c := start(t, env, DefaultTimeout)

	tools, err := c.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 6 {
		t.Fatalf("tools: %d", len(tools.Tools))
	}
	for _, tl := range tools.Tools {
		if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
			t.Errorf("%s must be marked read-only", tl.Name)
		}
	}

	var conns ConnList
	c.call("list_connections", nil, &conns)
	if len(conns.Connections) != 2 || conns.Connections[0].Database != env.DB || conns.Connections[0].Hosts[0] != "127.0.0.1:27017" {
		t.Fatalf("connections: %+v", conns)
	}

	// scope: "local" only sees its database, "all" sees every database
	var dbs DBList
	c.call("list_databases", map[string]any{"connection": "local"}, &dbs)
	if len(dbs.Databases) != 1 || dbs.Databases[0] != env.DB {
		t.Fatalf("scoped databases: %v", dbs)
	}
	c.call("list_databases", map[string]any{"connection": "all"}, &dbs)
	if len(dbs.Databases) < 2 {
		t.Fatalf("all databases: %v", dbs)
	}
	if text, isErr := c.call("count", map[string]any{"connection": "local", "database": "admin", "collection": "system.users"}, nil); !isErr || !strings.Contains(text, "limited to database") {
		t.Fatalf("scope: %q", text)
	}
	if text, isErr := c.call("find", map[string]any{"connection": "all", "collection": "users"}, nil); !isErr || !strings.Contains(text, "database is required") {
		t.Fatalf("no database: %q", text)
	}

	var colls CollList
	c.call("list_collections", map[string]any{"connection": "local"}, &colls)
	if len(colls.Collections) != 3 || colls.Collections[0].Name != "orders" || *colls.Collections[0].EstimatedDocs != 1000 {
		t.Fatalf("collections: %+v", colls)
	}

	var desc CollDescription
	c.call("describe_collection", map[string]any{"connection": "local", "collection": "orders"}, &desc)
	if desc.EstimatedDocs == nil || *desc.EstimatedDocs != 1000 || desc.View || len(desc.Indexes) != 2 || desc.Indexes[1].Keys != "{status: 1}" || desc.SampleDocs != sampleDocs {
		t.Fatalf("describe: %+v", desc)
	}
	types := map[string]map[string]int{}
	for _, f := range desc.Fields {
		types[f.Path] = f.Types
	}
	if types["total"]["string"] == 0 && types["total"]["double"] == 0 || types["items.sku"]["string"] == 0 {
		t.Fatalf("fields: %+v", desc.Fields)
	}

	text, isErr := c.call("find", map[string]any{
		"connection": "local", "collection": "orders",
		"filter": `{status: "paid", createdAt: {$gte: ISODate("2026-01-01")}}`, "projection": "{status: 1, total: 1}",
		"sort": "{_id: -1}", "limit": 3,
	}, nil)
	if isErr || !strings.HasPrefix(text, "3 documents (more exist") || strings.Count(text, `"status" : "paid"`) != 3 || !strings.Contains(text, `"_id" : ObjectId("`) {
		t.Fatalf("find:\n%s", text)
	}
	var n CountOut
	if text, isErr := c.call("count", map[string]any{"connection": "local", "collection": "orders", "filter": `{status: "paid"}`}, &n); isErr || n.Count != 250 {
		t.Fatalf("count: %q %+v", text, n)
	}

	for name, args := range map[string]map[string]any{
		"$where filter":        {"filter": `{$where: "sleep(1000) || true"}`},
		"$function projection": {"projection": `{x: {$function: {body: "return 1", args: [], lang: "js"}}}`},
		"$expr nested":         {"filter": `{$or: [{a: 1}, {$expr: {$gt: ["$a", 1]}}]}`},
		// the guard runs on the parsed document, so spelling tricks do not help
		"unicode-escaped key": {"filter": `{"\u0024where": "true"}`},
		"quoted key":          {"filter": `{'$where': "true"}`},
		"$where under $not":   {"filter": `{status: {$not: {$where: "true"}}}`},
		"$where as code":      {"filter": `{$where: {$code: "sleep(3000) || true"}}`},
		"$function in $let":   {"projection": `{x: {$let: {vars: {}, in: {$function: {body: "return 1", args: [], lang: "js"}}}}}`},
	} {
		args["connection"], args["collection"] = "local", "orders"
		if text, isErr := c.call("find", args, nil); !isErr || !strings.Contains(text, readonly.ErrForbiddenOperator.Error()) {
			t.Errorf("%s must be rejected: %q", name, text)
		}
	}
	if text, isErr := c.call("count", map[string]any{"connection": "local", "collection": "orders", "filter": `{$where: "true"}`}, nil); !isErr || !strings.Contains(text, readonly.ErrForbiddenOperator.Error()) {
		t.Errorf("count $where must be rejected: %q", text)
	}
	if text, isErr := c.call("find", map[string]any{"connection": "prod", "collection": "orders"}, nil); !isErr || !strings.Contains(text, "unknown connection") {
		t.Fatalf("unknown connection: %q", text)
	}
}

func TestTimeoutStopsServerOperation(t *testing.T) {
	env := testdb.New(t)
	testdb.SeedBig(t, env.Client.Database(env.DB), 200_000)
	s, c := start(t, env, 20*time.Millisecond)
	if _, _, err := s.client(context.Background(), "local"); err != nil { // connect outside the short timeout
		t.Fatal(err)
	}
	text, isErr := c.call("count", map[string]any{"connection": "local", "collection": "bigcoll", "filter": `{"meta.src": /z/, score: {$gte: 0}}`}, nil)
	if !isErr || !strings.Contains(text, "timeout") {
		t.Fatalf("want timeout, got %q", text)
	}
	running := func() int {
		var res bson.M
		if err := env.Client.Database("admin").RunCommand(context.Background(), bson.D{{Key: "currentOp", Value: 1}}).Decode(&res); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, op := range res["inprog"].(bson.A) {
			if d, ok := op.(bson.D); ok {
				for _, e := range d {
					if e.Key == "ns" && e.Value == env.DB+".bigcoll" {
						n++
					}
				}
			}
		}
		return n
	}
	for deadline := time.Now().Add(3 * time.Second); running() > 0; {
		if time.Now().After(deadline) {
			t.Fatal("count still running on the server")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Every hostile filter, projection, sort and name fails or reads harmlessly
// through every tool, scoped or not, and nothing changes.
func TestAttacksChangeNothingThroughMCP(t *testing.T) {
	env := testdb.New(t)
	before := env.Snapshot(t)
	_, c := start(t, env, 5*time.Second)
	for _, conn := range []string{"local", "all"} {
		for _, a := range env.FilterAttacks() {
			if a.Shell == "" {
				continue
			}
			for _, field := range []string{"filter", "projection", "sort"} {
				args := map[string]any{"connection": conn, "database": env.DB, "collection": "orders", field: a.Shell}
				if text, isErr := c.call("find", args, nil); !isErr {
					t.Errorf("%s: find %s %s must fail: %.80s", conn, field, a.Name, text)
				}
			}
			if text, isErr := c.call("count", map[string]any{"connection": conn, "database": env.DB, "collection": "orders", "filter": a.Shell}, nil); !isErr {
				t.Errorf("%s: count %s must fail: %.80s", conn, a.Name, text)
			}
		}
		for _, n := range env.NameAttacks() {
			for _, tool := range []string{"find", "count", "describe_collection"} {
				c.call(tool, map[string]any{"connection": conn, "database": n[0], "collection": n[1]}, nil)
			}
			c.call("list_collections", map[string]any{"connection": conn, "database": n[0]}, nil)
		}
		c.call("list_databases", map[string]any{"connection": conn}, nil)
	}
	if after := env.Snapshot(t); after != before {
		t.Fatalf("the database changed:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

// The server tells the agent what it is for and which connections exist.
func TestInstructions(t *testing.T) {
	env := testdb.New(t)
	_, c := start(t, env, DefaultTimeout)
	got := c.cs.InitializeResult().Instructions
	for _, want := range []string{"Read-only", "- all:", "only database " + env.DB, "Workflow:", "every database"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions lack %q:\n%s", want, got)
		}
	}
}

// TestConnectionsAreReadEachCall: a connection added, changed or removed in
// the app is used without restarting the server.
func TestConnectionsAreReadEachCall(t *testing.T) {
	env := testdb.New(t)
	var conns []config.Connection
	_, c := startWith(t, func() ([]config.Connection, error) { return slices.Clone(conns), nil }, DefaultTimeout)
	var dbs DBList
	if text, isErr := c.call("list_databases", map[string]any{"connection": "x"}, &dbs); !isErr || !strings.Contains(text, "unknown connection") {
		t.Fatalf("before adding: %q", text)
	}

	x := env.Conn("x")
	conns = []config.Connection{x}
	if text, isErr := c.call("list_databases", map[string]any{"connection": "x"}, &dbs); isErr || len(dbs.Databases) != 1 {
		t.Fatalf("added, limited: %q %v", text, dbs)
	}

	x.Database = "" // settings changed: reopened without the limit
	conns = []config.Connection{x}
	if text, isErr := c.call("list_databases", map[string]any{"connection": "x"}, &dbs); isErr || len(dbs.Databases) < 2 {
		t.Fatalf("changed: %q %v", text, dbs)
	}

	conns = nil
	if text, isErr := c.call("list_databases", map[string]any{"connection": "x"}, &dbs); !isErr || !strings.Contains(text, "unknown connection") {
		t.Fatalf("after removing: %q", text)
	}
}

func TestFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.yaml")
	names := func(load func() ([]config.Connection, error)) []string {
		t.Helper()
		conns, err := load()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range conns {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(FromFile(path, nil)); len(got) != 0 {
		t.Fatalf("missing file: %v", got)
	}
	yaml := "connections:\n" +
		"  - {name: on, uri: \"mongodb://h\", mcp: true}\n" +
		"  - {name: off, uri: \"mongodb://h\"}\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := names(FromFile(path, nil)); !slices.Equal(got, []string{"on"}) {
		t.Fatalf("no names: %v", got)
	}
	if got := names(FromFile(path, []string{"off"})); !slices.Equal(got, []string{"off"}) {
		t.Fatalf("named: %v", got)
	}
}

// find cuts long values with their full size, and stops reading once the
// documents pass maxRead bytes instead of loading them all.
func TestFindBoundsSize(t *testing.T) {
	env := testdb.New(t)
	_, c := start(t, env, DefaultTimeout)
	docs := []any{bson.D{{Key: "_id", Value: 0}, {Key: "v", Value: strings.Repeat("€", 50_000)}, {Key: "w", Value: strings.Repeat("a", maxValue)}}}
	for i := 1; i <= 60; i++ {
		docs = append(docs, bson.D{{Key: "_id", Value: i}, {Key: "v", Value: strings.Repeat("x", 100_000)}})
	}
	if _, err := env.Client.Database(env.DB).Collection("bigvals").InsertMany(context.Background(), docs); err != nil {
		t.Fatal(err)
	}

	text, isErr := c.call("find", map[string]any{"connection": "local", "collection": "bigvals", "filter": "{_id: 0}"}, nil)
	if isErr || !strings.Contains(text, `"v" : "`+strings.Repeat("€", maxValue)+`…" /* 150000 bytes, cut */`) ||
		!strings.Contains(text, `"w" : "`+strings.Repeat("a", maxValue)+`"`) {
		t.Fatalf("cut values:\n%.300s", text)
	}

	// one document of many short fields: no value is cut, the text is
	wide := bson.D{{Key: "_id", Value: -1}}
	for i := range 20_000 {
		wide = append(wide, bson.E{Key: fmt.Sprintf("f%d", i), Value: i})
	}
	if _, err := env.Client.Database(env.DB).Collection("bigvals").InsertOne(context.Background(), wide); err != nil {
		t.Fatal(err)
	}
	text, isErr = c.call("find", map[string]any{"connection": "local", "collection": "bigvals", "filter": "{_id: -1}"}, nil)
	if isErr || len(text) > maxText+200 || !strings.Contains(text, "/* document cut:") {
		t.Fatalf("first document: %d characters, ends %q", len(text), text[max(len(text)-120, 0):])
	}

	text, isErr = c.call("find", map[string]any{"connection": "local", "collection": "bigvals", "filter": "{_id: {$gt: 0}}", "limit": 100}, nil)
	var n int
	if _, err := fmt.Sscanf(text, "%d documents", &n); isErr || err != nil || n >= 60 || n < 30 || !strings.Contains(text, "(more exist") {
		t.Fatalf("read budget: %d documents, %.120s", n, text)
	}
}

// Without a sort, find returns _id order, not the server's natural order.
func TestFindDefaultSort(t *testing.T) {
	env := testdb.New(t)
	_, c := start(t, env, DefaultTimeout)
	docs := []any{bson.D{{Key: "_id", Value: 2}}, bson.D{{Key: "_id", Value: 1}}, bson.D{{Key: "_id", Value: 3}}}
	if _, err := env.Client.Database(env.DB).Collection("unsorted").InsertMany(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
	text, isErr := c.call("find", map[string]any{"connection": "local", "collection": "unsorted"}, nil)
	i1, i2, i3 := strings.Index(text, `"_id" : 1`), strings.Index(text, `"_id" : 2`), strings.Index(text, `"_id" : 3`)
	if isErr || i1 < 0 || !(i1 < i2 && i2 < i3) {
		t.Errorf("default order:\n%s", text)
	}
}

// A view has no indexes and no count of its own: describe says it is a
// view and still samples its fields.
func TestDescribeView(t *testing.T) {
	env := testdb.New(t)
	_, c := start(t, env, DefaultTimeout)
	db := env.Client.Database(env.DB)
	if err := db.CreateView(context.Background(), "paid", "orders", bson.A{bson.D{{Key: "$match", Value: bson.D{{Key: "status", Value: "paid"}}}}}); err != nil {
		t.Fatal(err)
	}
	var desc CollDescription
	text, isErr := c.call("describe_collection", map[string]any{"connection": "local", "collection": "paid"}, &desc)
	if isErr || !desc.View || desc.EstimatedDocs != nil || len(desc.Indexes) != 0 || desc.SampleDocs == 0 || len(desc.Fields) == 0 {
		t.Fatalf("describe view: %s", text)
	}
}

// describe_collection returns each index's TTL and other options, not only
// its keys.
func TestDescribeIndexOptions(t *testing.T) {
	env := testdb.New(t)
	_, c := start(t, env, DefaultTimeout)
	err := env.Client.Database(env.DB).RunCommand(context.Background(), bson.D{
		{Key: "createIndexes", Value: "orders"},
		{Key: "indexes", Value: bson.A{
			bson.D{{Key: "key", Value: bson.D{{Key: "createdAt", Value: 1}}}, {Key: "name", Value: "createdAt_1"}, {Key: "expireAfterSeconds", Value: 86400}},
			bson.D{{Key: "key", Value: bson.D{{Key: "total", Value: -1}}}, {Key: "name", Value: "total_-1"}, {Key: "hidden", Value: true},
				{Key: "partialFilterExpression", Value: bson.D{{Key: "status", Value: "paid"}}}},
		}},
	}).Err()
	if err != nil {
		t.Fatal(err)
	}
	var desc CollDescription
	text, _ := c.call("describe_collection", map[string]any{"connection": "local", "collection": "orders"}, &desc)
	ixs := map[string]IndexInfo{}
	for _, ix := range desc.Indexes {
		ixs[ix.Name] = ix
	}
	ttl, part, id := ixs["createdAt_1"], ixs["total_-1"], ixs["_id_"]
	if ttl.ExpireAfterSeconds == nil || *ttl.ExpireAfterSeconds != 86400 || ttl.Options != "" ||
		part.ExpireAfterSeconds != nil || part.Keys != "{total: -1}" || part.Options != `{hidden: true, partialFilterExpression: {status: "paid"}}` ||
		!id.Unique {
		t.Fatalf("index options: %s", text)
	}
}

// silentServer accepts connections and never answers: connecting to it
// hangs until the call's timeout.
func silentServer(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			_ = c.Close()
		}
	})
	return ln.Addr().(*net.TCPAddr).Port
}

// A connection that hangs while opening does not hold up the others.
func TestHangingConnectionDoesNotBlockOthers(t *testing.T) {
	env := testdb.New(t)
	port := silentServer(t)
	local := env.Conn("local")
	dead := env.Conn("dead")
	dead.URI = fmt.Sprintf("mongodb://127.0.0.1:%d/?directConnection=true", port)
	_, c := startWith(t, func() ([]config.Connection, error) { return []config.Connection{local, dead}, nil }, 3*time.Second)
	call := func(conn string) { c.call("list_collections", map[string]any{"connection": conn}, nil) }
	deadCall := func() {
		_, _ = c.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_collections", Arguments: map[string]any{"connection": "dead"}})
	}
	localName := local.Name
	call(localName) // already open
	done := make(chan struct{})
	go func() { deadCall(); close(done) }()
	time.Sleep(300 * time.Millisecond) // the dead one is opening now
	start := time.Now()
	call(localName)
	if d := time.Since(start); d > time.Second {
		t.Errorf("a call to another connection waited %v for the hanging one", d)
	}
	<-done
}
