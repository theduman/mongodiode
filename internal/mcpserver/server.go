// Package mcpserver exposes the configured connections to AI agents as an
// MCP server (stdio). Everything goes through readonly.Client, which only
// has read methods (no aggregate, no free-form commands), so an agent cannot
// write even when the user could.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/filter"
	"github.com/theduman/mongodiode/internal/readonly"
	"github.com/theduman/mongodiode/internal/schema"
)

const (
	DefaultTimeout = 30 * time.Second
	defaultLimit   = 20
	maxLimit       = 100
	maxText        = 100_000 // characters of documents per find result
	maxValue       = 2000    // characters of a string (bytes of binary data); longer ones are cut
	// find stops reading once the documents add up to more than maxRead
	// bytes of BSON, so large documents do not fill the memory first.
	maxRead    = 4 << 20
	sampleDocs = 40
)

type Options struct {
	// Conns returns the connections agents may use. It is called on every
	// tool call, so connections added or changed in the app are used
	// without restarting the server.
	Conns    func() ([]config.Connection, error)
	Password func(connName string) (string, error)
	Timeout  time.Duration // per tool call
	Version  string
}

type Server struct {
	opts Options
	mu   sync.Mutex // guards the maps, never held while connecting
	open map[string]*readonly.Client
	cfgs map[string]config.Connection // the settings each open client was opened with
	lock map[string]*sync.Mutex       // one per connection, held while it opens
}

// FromFile reads the connections from the config file on every call: the
// named ones, or with no names the ones marked for MCP. A missing file
// means no connections.
func FromFile(path string, names []string) func() ([]config.Connection, error) {
	return func() ([]config.Connection, error) {
		all, err := config.Load(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(all, func(c config.Connection) bool {
			if len(names) > 0 {
				return !slices.Contains(names, c.Name)
			}
			return !c.MCP
		}), nil
	}
}

func New(o Options) *Server {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Password == nil {
		o.Password = config.Password
	}
	return &Server{opts: o, open: map[string]*readonly.Client{}, cfgs: map[string]config.Connection{}, lock: map[string]*sync.Mutex{}}
}

// Run serves MCP on stdin/stdout until the client disconnects.
func (s *Server) Run(ctx context.Context) error {
	defer s.Close()
	return s.MCP().Run(ctx, &mcp.StdioTransport{})
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, c := range s.open {
		_ = c.Close()
		delete(s.open, name)
	}
}

// MCP builds the protocol server with its tools.
func (s *Server) MCP() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: config.AppName, Version: s.opts.Version},
		&mcp.ServerOptions{Instructions: s.instructions()})
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_connections",
		Description: "List the MongoDB connections you may use.",
		Annotations: ro,
	}, s.listConnections)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_databases",
		Description: "List the databases of a connection.",
		Annotations: ro,
	}, s.listDatabases)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_collections",
		Description: "List the collections and views of a database with their estimated document counts.",
		Annotations: ro,
	}, s.listCollections)
	mcp.AddTool(srv, &mcp.Tool{
		Name: "describe_collection",
		Description: fmt.Sprintf("Describe a collection: estimated document count, indexes with their options (unique, TTL, partial filter, …), and the fields found in %d sample documents "+
			"(dotted paths, their types, and in how many samples they appear).", sampleDocs),
		Annotations: ro,
	}, s.describeCollection)
	mcp.AddTool(srv, &mcp.Tool{
		Name: "find",
		Description: "Find documents. filter, projection and sort use mongo shell syntax, e.g. " +
			`{status: "paid", total: {$gt: 100}, _id: ObjectId("…"), createdAt: {$gte: ISODate("2026-01-01")}}. ` +
			"$where, $function, $accumulator and $expr are not allowed. " +
			fmt.Sprintf("limit: default %d, at most %d; the result says when more documents exist. ", defaultLimit, maxLimit) +
			"Documents are returned in mongo shell format.",
		Annotations: ro,
	}, s.find)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "count",
		Description: "Count the documents matching a filter (mongo shell syntax; empty = all). This scans; prefer the estimate from list_collections for whole collections.",
		Annotations: ro,
	}, s.count)
	return srv
}

// instructions tell the agent, when it connects, what this server is for,
// which connections it may use and how to work with them.
func (s *Server) instructions() string {
	var sb strings.Builder
	sb.WriteString("Read-only access to MongoDB databases the user configured in mongodiode. " +
		"Use these tools whenever a question is about data, collections or document structure in these databases.\n\n" +
		"Connections (the user can add more while you work; list_connections shows the current ones):\n")
	conns, _ := s.opts.Conns()
	if len(conns) == 0 {
		sb.WriteString("- none yet: the user turns MCP on for a connection in mongodiode\n")
	}
	for _, c := range conns {
		scope := "every database the user can read; pass database in each call"
		if c.Database != "" {
			scope = "only database " + c.Database + "; database may be left out"
		}
		fmt.Fprintf(&sb, "- %s: %s, %s\n", c.Name, strings.Join(c.Hosts(), ","), scope)
	}
	fmt.Fprintf(&sb, "\nWorkflow: list_collections (with document estimates), describe_collection for indexes and the "+
		"fields and types found in sample documents, then find or count. Filters, projections and sorts use mongo "+
		"shell syntax, e.g. {status: \"paid\", createdAt: {$gte: ISODate(\"2026-01-01\")}}. Prefer count and narrow "+
		"filters on indexed fields over reading many documents: find returns at most %d documents per call and a call "+
		"stops after %s. There is no aggregate and nothing can write; $where, $function, $accumulator and $expr are "+
		"rejected.", maxLimit, s.opts.Timeout)
	return sb.String()
}

// ---------------------------------------------------------------- tools

type ConnInfo struct {
	Name     string   `json:"name"`
	Hosts    []string `json:"hosts"`
	User     string   `json:"user,omitempty"`
	Database string   `json:"database,omitempty" jsonschema:"empty: every database of the server"`
}

type ConnList struct {
	Connections []ConnInfo `json:"connections"`
}

func (s *Server) listConnections(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ConnList, error) {
	out := ConnList{Connections: []ConnInfo{}}
	conns, err := s.opts.Conns()
	if err != nil {
		return nil, out, fmt.Errorf("cannot read the connections: %w", err)
	}
	for _, c := range conns {
		out.Connections = append(out.Connections, ConnInfo{Name: c.Name, Hosts: c.Hosts(), User: c.Username(), Database: c.Database})
	}
	return nil, out, nil
}

type ConnIn struct {
	Connection string `json:"connection" jsonschema:"connection name from list_connections"`
}

type DBList struct {
	Databases []string `json:"databases"`
}

func (s *Server) listDatabases(ctx context.Context, _ *mcp.CallToolRequest, in ConnIn) (*mcp.CallToolResult, DBList, error) {
	out := DBList{Databases: []string{}}
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	cl, cfg, err := s.client(ctx, in.Connection)
	if err != nil {
		return nil, out, err
	}
	if cfg.Database != "" {
		out.Databases = append(out.Databases, cfg.Database)
		return nil, out, nil
	}
	dbs, err := cl.ListDatabases(ctx)
	if err != nil {
		return nil, out, s.fail(ctx, err)
	}
	for _, d := range dbs {
		out.Databases = append(out.Databases, d.Name)
	}
	return nil, out, nil
}

type DBIn struct {
	Connection string `json:"connection" jsonschema:"connection name from list_connections"`
	Database   string `json:"database,omitempty" jsonschema:"may be empty if the connection has a database"`
}

type CollInfo struct {
	Name          string `json:"name"`
	View          bool   `json:"view,omitempty"`
	EstimatedDocs *int64 `json:"estimated_documents,omitempty"`
}

type CollList struct {
	Database    string     `json:"database"`
	Collections []CollInfo `json:"collections"`
}

func (s *Server) listCollections(ctx context.Context, _ *mcp.CallToolRequest, in DBIn) (*mcp.CallToolResult, CollList, error) {
	out := CollList{Collections: []CollInfo{}}
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	cl, db, err := s.clientDB(ctx, in.Connection, in.Database)
	if err != nil {
		return nil, out, err
	}
	out.Database = db
	colls, err := cl.ListCollections(ctx, db)
	if err != nil {
		return nil, out, s.fail(ctx, err)
	}
	for _, c := range colls {
		ci := CollInfo{Name: c.Name, View: c.View}
		if !c.View {
			if n, err := cl.EstimatedCount(ctx, db, c.Name); err == nil {
				ci.EstimatedDocs = &n
			}
		}
		out.Collections = append(out.Collections, ci)
	}
	return nil, out, nil
}

type CollIn struct {
	Connection string `json:"connection" jsonschema:"connection name from list_connections"`
	Database   string `json:"database,omitempty" jsonschema:"may be empty if the connection has a database"`
	Collection string `json:"collection"`
}

type FieldInfo struct {
	Path    string         `json:"path"`
	Present int            `json:"present" jsonschema:"number of sample documents that have the field"`
	Types   map[string]int `json:"types"`
}

type IndexInfo struct {
	Name               string `json:"name"`
	Keys               string `json:"keys"`
	Unique             bool   `json:"unique,omitempty"`
	ExpireAfterSeconds *int64 `json:"expire_after_seconds,omitempty" jsonschema:"TTL index: documents are deleted this many seconds after the date in the key field"`
	Options            string `json:"options,omitempty" jsonschema:"every other option the server lists, in shell syntax, e.g. {sparse: true, partialFilterExpression: {status: \"paid\"}}"`
}

type CollDescription struct {
	View          bool        `json:"view,omitempty" jsonschema:"a view: no indexes and no estimate of its own (counting it runs its pipeline)"`
	EstimatedDocs *int64      `json:"estimated_documents,omitempty"`
	Indexes       []IndexInfo `json:"indexes"`
	SampleDocs    int         `json:"sample_documents"`
	Fields        []FieldInfo `json:"fields"`
}

func (s *Server) describeCollection(ctx context.Context, _ *mcp.CallToolRequest, in CollIn) (*mcp.CallToolResult, CollDescription, error) {
	out := CollDescription{Indexes: []IndexInfo{}, Fields: []FieldInfo{}}
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	cl, db, err := s.clientDB(ctx, in.Connection, in.Database)
	if err != nil {
		return nil, out, err
	}
	colls, err := cl.ListCollections(ctx, db)
	if err != nil {
		return nil, out, s.fail(ctx, err)
	}
	out.View = slices.ContainsFunc(colls, func(c readonly.CollInfo) bool { return c.Name == in.Collection && c.View })
	var ixs []readonly.IndexInfo
	if !out.View {
		n, err := cl.EstimatedCount(ctx, db, in.Collection)
		if err != nil {
			return nil, out, s.fail(ctx, err)
		}
		out.EstimatedDocs = &n
		if ixs, err = cl.ListIndexes(ctx, db, in.Collection); err != nil {
			return nil, out, s.fail(ctx, err)
		}
	}
	for _, ix := range ixs {
		keys := make([]string, len(ix.Keys))
		for i, k := range ix.Keys {
			keys[i] = filter.Key(k.Field) + ": " + k.Dir
		}
		opts := make([]string, len(ix.Options))
		for i, o := range ix.Options {
			opts[i] = filter.Key(o.Key()) + ": " + bsonfmt.InlineShell(o.Value())
		}
		info := IndexInfo{Name: ix.Name, Keys: "{" + strings.Join(keys, ", ") + "}", Unique: ix.Unique || ix.Name == "_id_", ExpireAfterSeconds: ix.TTL}
		if len(opts) > 0 {
			info.Options = "{" + strings.Join(opts, ", ") + "}"
		}
		out.Indexes = append(out.Indexes, info)
	}
	docs, err := cl.Sample(ctx, db, in.Collection, sampleDocs)
	if err != nil {
		return nil, out, s.fail(ctx, err)
	}
	sc := schema.Infer(docs)
	out.SampleDocs = sc.Docs
	for _, f := range sc.Fields {
		out.Fields = append(out.Fields, FieldInfo{Path: f.Path, Present: f.Count, Types: f.Types})
	}
	return nil, out, nil
}

type FindIn struct {
	Connection string `json:"connection" jsonschema:"connection name from list_connections"`
	Database   string `json:"database,omitempty" jsonschema:"may be empty if the connection has a database"`
	Collection string `json:"collection"`
	Filter     string `json:"filter,omitempty" jsonschema:"mongo shell syntax; empty = all documents"`
	Projection string `json:"projection,omitempty" jsonschema:"e.g. {name: 1, email: 1}"`
	Sort       string `json:"sort,omitempty" jsonschema:"e.g. {createdAt: -1}; default: _id ascending. Equal values have no fixed order: to page with skip, end the sort with _id, e.g. {createdAt: -1, _id: 1}"`
	Skip       int64  `json:"skip,omitempty" jsonschema:"documents to pass over; pages may shift if the collection changes meanwhile"`
	Limit      int64  `json:"limit,omitempty" jsonschema:"default 20, at most 100"`
}

func (s *Server) find(ctx context.Context, _ *mcp.CallToolRequest, in FindIn) (*mcp.CallToolResult, any, error) {
	q, err := findQuery(in)
	if err != nil {
		return nil, nil, err // before connecting: nothing reaches the server
	}
	want := q.Limit
	q.Limit++ // one extra document tells whether more exist
	q.MaxBytes = maxRead
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	cl, db, err := s.clientDB(ctx, in.Connection, in.Database)
	if err != nil {
		return nil, nil, err
	}
	docs, err := cl.Find(ctx, db, in.Collection, q)
	if err != nil {
		return nil, nil, s.fail(ctx, err)
	}
	read := 0
	for _, d := range docs {
		read += len(d)
	}
	more := int64(len(docs)) > want || read > maxRead
	docs = docs[:min(int64(len(docs)), want)]
	var b strings.Builder
	shown := 0
	for _, d := range docs {
		text, err := bsonfmt.DocShellCut(d, maxValue)
		if err != nil {
			return nil, nil, err
		}
		if shown > 0 && b.Len()+len(text) > maxText {
			more = true
			break
		}
		if len(text) > maxText { // the first document alone is too long
			n := maxText
			for n > 0 && !utf8.RuneStart(text[n]) {
				n--
			}
			text = fmt.Sprintf("%s\n/* document cut: %d of %d characters shown; use a projection */", text[:n], n, len(text))
		}
		b.WriteString(text + "\n")
		shown++
	}
	head := fmt.Sprintf("%d documents", shown)
	if shown == 1 {
		head = "1 document"
	}
	if more {
		head += " (more exist: narrow the filter, or use skip/limit)"
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: head + "\n" + b.String()}}}, nil, nil
}

func findQuery(in FindIn) (readonly.FindQuery, error) {
	var q readonly.FindQuery
	var err error
	if q.Filter, err = filter.Parse(in.Filter); err != nil {
		return q, fmt.Errorf("filter: %w", err)
	}
	if q.Projection, err = filter.Parse(in.Projection); err != nil {
		return q, fmt.Errorf("projection: %w", err)
	}
	keys, err := filter.ParseSort(in.Sort)
	if err != nil {
		return q, fmt.Errorf("sort: %w", err)
	}
	if len(keys) == 0 {
		// without a sort the server returns documents in no fixed order;
		// _id ascending is the documented default and uses the _id index
		keys = []filter.SortKey{{Field: "_id"}}
	}
	for _, k := range keys {
		dir := 1
		if k.Desc {
			dir = -1
		}
		q.Sort = append(q.Sort, bson.E{Key: k.Field, Value: dir})
	}
	if err := readonly.CheckFilter(q.Filter); err != nil {
		return q, err
	}
	if err := readonly.CheckFilter(q.Projection); err != nil {
		return q, err
	}
	if in.Skip < 0 {
		return q, errors.New("skip cannot be negative")
	}
	q.Skip = in.Skip
	switch q.Limit = in.Limit; {
	case q.Limit <= 0:
		q.Limit = defaultLimit
	case q.Limit > maxLimit:
		q.Limit = maxLimit
	}
	return q, nil
}

type CountIn struct {
	Connection string `json:"connection" jsonschema:"connection name from list_connections"`
	Database   string `json:"database,omitempty" jsonschema:"may be empty if the connection has a database"`
	Collection string `json:"collection"`
	Filter     string `json:"filter,omitempty" jsonschema:"mongo shell syntax; empty = all documents"`
}

type CountOut struct {
	Count int64 `json:"count"`
}

func (s *Server) count(ctx context.Context, _ *mcp.CallToolRequest, in CountIn) (*mcp.CallToolResult, CountOut, error) {
	f, err := filter.Parse(in.Filter)
	if err != nil {
		return nil, CountOut{}, fmt.Errorf("filter: %w", err)
	}
	if err := readonly.CheckFilter(f); err != nil {
		return nil, CountOut{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	cl, db, err := s.clientDB(ctx, in.Connection, in.Database)
	if err != nil {
		return nil, CountOut{}, err
	}
	n, err := cl.Count(ctx, db, in.Collection, f)
	if err != nil {
		return nil, CountOut{}, s.fail(ctx, err)
	}
	return nil, CountOut{Count: n}, nil
}

// ---------------------------------------------------------------- helpers

// client returns the open client, connecting on first use. Only the
// connections given in Options can be used. A connection whose settings
// changed since it was opened is reopened.
func (s *Server) client(ctx context.Context, name string) (*readonly.Client, config.Connection, error) {
	conns, err := s.opts.Conns()
	if err != nil {
		return nil, config.Connection{}, fmt.Errorf("cannot read the connections: %w", err)
	}
	i := slices.IndexFunc(conns, func(c config.Connection) bool { return c.Name == name })
	if i < 0 {
		return nil, config.Connection{}, fmt.Errorf("unknown connection %q: call list_connections", name)
	}
	cfg := conns[i]
	// Opening holds only this connection's lock: an unreachable server
	// does not hold up calls to the other connections.
	l := s.connLock(name)
	l.Lock()
	defer l.Unlock()
	s.mu.Lock()
	cl, ok := s.open[name]
	same := s.cfgs[name] == cfg
	s.mu.Unlock()
	if ok {
		if same {
			return cl, cfg, nil
		}
		_ = cl.Close()
		s.mu.Lock()
		delete(s.open, name)
		s.mu.Unlock()
	}
	pw, err := s.opts.Password(name)
	if err != nil {
		return nil, cfg, fmt.Errorf("cannot read the password: %w", err)
	}
	cl, err = readonly.Open(ctx, cfg, pw)
	if err != nil {
		return nil, cfg, err
	}
	s.mu.Lock()
	s.open[name] = cl
	s.cfgs[name] = cfg
	s.mu.Unlock()
	return cl, cfg, nil
}

func (s *Server) connLock(name string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock[name] == nil {
		s.lock[name] = &sync.Mutex{}
	}
	return s.lock[name]
}

// clientDB also resolves the database: a connection limited to one database
// only allows that one.
func (s *Server) clientDB(ctx context.Context, conn, db string) (*readonly.Client, string, error) {
	cl, cfg, err := s.client(ctx, conn)
	if err != nil {
		return nil, "", err
	}
	switch {
	case cfg.Database == "" && db == "":
		return nil, "", errors.New("database is required: this connection has no default database (see list_databases)")
	case cfg.Database == "":
		return cl, db, nil
	case db == "" || db == cfg.Database:
		return cl, cfg.Database, nil
	}
	return nil, "", fmt.Errorf("connection %q is limited to database %q", cfg.Name, cfg.Database)
}

// fail turns a call that ran out of time into a clear message.
func (s *Server) fail(ctx context.Context, err error) error {
	// the server may report MaxTimeMSExpired a moment before ctx expires
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, readonly.ErrTimeout) {
		return fmt.Errorf("stopped after %s (timeout); narrow the filter", s.opts.Timeout)
	}
	return err
}
