// Package readonly is the ONLY package allowed to import the MongoDB client
// (go.mongodb.org/mongo-driver/v2/mongo). It exposes read methods only; the
// rest of the app physically cannot reach a write method. imports_test.go
// enforces this together with a scan for write calls in this package.
package readonly

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"

	"github.com/theduman/mongodiode/internal/config"
)

type Info struct {
	Version  string
	Topology string // "standalone", "RS rs0 · secondary", "mongos"
	RWPrivs  []string
	NoAuth   bool // server accepted the connection without a user
	TLS      bool
	ReadPref string
}

func (i Info) RWUser() bool { return len(i.RWPrivs) > 0 || i.NoAuth }

type Client struct {
	c    *mongo.Client
	rp   *readpref.ReadPref
	Conn config.Connection
	Info Info
}

type DBInfo struct {
	Name       string
	SizeOnDisk int64
}

type CollInfo struct {
	Name string
	View bool
}

type IndexKey struct {
	Field string
	Dir   string // "1", "-1", "text", "2dsphere", …
}

type IndexInfo struct {
	Name    string
	Keys    []IndexKey
	Unique  bool
	TTL     *int64            // expireAfterSeconds; nil = not a TTL index
	Options []bson.RawElement // every other option, as the server lists it
}

// FindQuery is everything a page read needs.
type FindQuery struct {
	Filter     bson.D
	Sort       bson.D
	Projection bson.D
	Skip       int64
	Limit      int64
	// MaxBytes stops reading once the documents read add up to more than
	// MaxBytes of BSON (the first is always kept); 0 = no limit.
	MaxBytes int
}

// verifyChain checks that the server certificate chains to roots, without
// checking the host name. Certificates the server sends after its own are
// only used as intermediates, never trusted as roots.
func verifyChain(roots *x509.CertPool) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("tls: server sent no certificate")
		}
		inter := x509.NewCertPool()
		for _, cert := range cs.PeerCertificates[1:] {
			inter.AddCert(cert)
		}
		_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter})
		return err
	}
}

func Open(ctx context.Context, c config.Connection, password string) (*Client, error) {
	opts := options.Client().ApplyURI(c.URI)
	if err := opts.Validate(); err != nil {
		return nil, fmt.Errorf("uri: %w", err)
	}
	opts.SetConnectTimeout(10 * time.Second)
	opts.SetServerSelectionTimeout(10 * time.Second)
	opts.SetAppName(config.AppName)
	// A readPreference in the URI wins, with its readPreferenceTags and
	// maxStalenessSeconds; otherwise the connection's mode is used.
	rp := opts.ReadPreference
	if rp == nil {
		mode, err := readpref.ModeFromString(c.ReadPreference)
		if err != nil {
			return nil, err
		}
		if rp, err = readpref.New(mode); err != nil {
			return nil, err
		}
		opts.SetReadPreference(rp)
	}
	if password != "" && opts.Auth != nil && opts.Auth.Username != "" {
		opts.Auth.Password = password
		opts.Auth.PasswordSet = true
	}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("cannot read caFile: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificate in caFile: %s", c.CAFile)
		}
		tc := opts.TLSConfig
		if tc == nil {
			tc = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		tc.RootCAs = pool
		opts.SetTLSConfig(tc)
	}
	if c.AllowInvalidCertificates() {
		// Ignored by the Go driver: the certificate would still be checked
		// and the connection refused with a confusing certificate error.
		return nil, errors.New("tlsAllowInvalidCertificates is not supported: to skip only the host name check use tlsAllowInvalidHostnames=true with a CA file (tlsCAFile or caFile); tlsInsecure=true turns off all certificate checks (not recommended)")
	}
	if c.AllowInvalidHostnames() {
		// The Go driver ignores tlsAllowInvalidHostnames. Go has no "chain
		// only" check either: skip the built-in one (which includes the host
		// name) and verify the chain ourselves.
		tc := opts.TLSConfig
		switch {
		case tc == nil || tc.RootCAs == nil:
			return nil, errors.New("tlsAllowInvalidHostnames needs tls=true and a CA file (tlsCAFile in the URI or caFile)")
		case tc.InsecureSkipVerify:
			return nil, errors.New("tlsAllowInvalidHostnames and tlsInsecure cannot be used together")
		}
		tc.InsecureSkipVerify = true
		tc.VerifyConnection = verifyChain(tc.RootCAs)
	}

	mc, err := mongo.Connect(opts)
	if err != nil {
		return nil, err
	}
	cl := &Client{c: mc, rp: rp, Conn: c}
	cl.Info.TLS = opts.TLSConfig != nil
	cl.Info.ReadPref = rp.Mode().String()
	if err := cl.init(ctx); err != nil {
		_ = mc.Disconnect(context.Background())
		return nil, err
	}
	return cl, nil
}

func (cl *Client) init(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := cl.c.Ping(ctx, nil); err != nil {
		return fmt.Errorf("cannot connect: %w", err)
	}
	if bi, err := cl.adminCommand(ctx, "buildInfo"); err == nil {
		if v, ok := bi.Lookup("version").StringValueOK(); ok {
			cl.Info.Version = v
		}
	}
	if hello, err := cl.adminCommand(ctx, "hello"); err == nil {
		cl.Info.Topology = topology(hello)
	}
	cs, err := cl.adminCommand(ctx, "connectionStatus")
	if err != nil {
		return fmt.Errorf("cannot read privileges: %w", err)
	}
	cl.Info.RWPrivs, cl.Info.NoAuth = writePrivileges(cs)
	return nil
}

// allowedCommands are the only commands RunCommand may ever send. All three
// are read-only diagnostics.
var allowedCommands = map[string]bson.D{
	"connectionStatus": {{Key: "connectionStatus", Value: 1}, {Key: "showPrivileges", Value: true}},
	"hello":            {{Key: "hello", Value: 1}},
	"buildInfo":        {{Key: "buildInfo", Value: 1}},
}

func (cl *Client) adminCommand(ctx context.Context, name string) (bson.Raw, error) {
	cmd, ok := allowedCommands[name]
	if !ok {
		return nil, fmt.Errorf("command not allowed: %s", name)
	}
	// The driver sends commands to the primary unless told otherwise; these
	// work on any member, so they follow the connection's read preference
	// (a secondary-only replica set can still be opened).
	return cl.c.Database("admin").RunCommand(ctx, cmd, options.RunCmd().SetReadPreference(cl.rp)).Raw()
}

func topology(hello bson.Raw) string {
	if msg, ok := hello.Lookup("msg").StringValueOK(); ok && msg == "isdbgrid" {
		return "mongos"
	}
	set, ok := hello.Lookup("setName").StringValueOK()
	if !ok {
		return "standalone"
	}
	role := "secondary"
	if p, ok := hello.Lookup("isWritablePrimary").BooleanOK(); ok && p {
		role = "primary"
	}
	return "RS " + set + " · " + role
}

var writeActions = map[string]bool{
	"insert": true, "update": true, "remove": true, "createCollection": true, "dropCollection": true,
	"dropDatabase": true, "createIndex": true, "dropIndex": true, "renameCollectionSameDB": true,
	"collMod": true, "convertToCapped": true, "emptycapped": true, "bypassDocumentValidation": true,
	"applyOps": true, "anyAction": true, "dropUser": true, "createUser": true, "grantRole": true,
}

// writePrivileges reads connectionStatus. noAuth is true when no user is
// authenticated (auth disabled): then anyone can write.
func writePrivileges(cs bson.Raw) (privs []string, noAuth bool) {
	users, _ := cs.Lookup("authInfo", "authenticatedUsers").ArrayOK()
	if vals, _ := users.Values(); len(vals) == 0 {
		return nil, true
	}
	arr, ok := cs.Lookup("authInfo", "authenticatedUserPrivileges").ArrayOK()
	if !ok {
		return nil, false
	}
	seen := map[string]bool{}
	vals, _ := arr.Values()
	for _, v := range vals {
		doc, ok := v.DocumentOK()
		if !ok {
			continue
		}
		actions, _ := doc.Lookup("actions").ArrayOK()
		avs, _ := actions.Values()
		for _, a := range avs {
			s, _ := a.StringValueOK()
			if writeActions[s] && !seen[s] {
				seen[s] = true
				privs = append(privs, s)
			}
		}
	}
	sort.Strings(privs)
	return privs, false
}

func (cl *Client) Close() error { return cl.c.Disconnect(context.Background()) }

// ---------------------------------------------------------------- reads

func (cl *Client) ListDatabases(ctx context.Context) ([]DBInfo, error) {
	res, err := cl.c.ListDatabases(ctx, bson.D{})
	if err != nil {
		return nil, friendly(err)
	}
	out := make([]DBInfo, 0, len(res.Databases))
	for _, d := range res.Databases {
		out = append(out, DBInfo{Name: d.Name, SizeOnDisk: d.SizeOnDisk})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (cl *Client) ListCollections(ctx context.Context, db string) ([]CollInfo, error) {
	specs, err := cl.c.Database(db).ListCollectionSpecifications(ctx, bson.D{})
	if err != nil {
		return nil, friendly(err)
	}
	var out []CollInfo
	for _, s := range specs {
		if strings.HasPrefix(s.Name, "system.") {
			continue
		}
		out = append(out, CollInfo{Name: s.Name, View: s.Type == "view"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (cl *Client) ListIndexes(ctx context.Context, db, coll string) ([]IndexInfo, error) {
	// List, not ListSpecifications: that one drops the partial filter,
	// collation and other options
	cur, err := cl.c.Database(db).Collection(coll).Indexes().List(ctx)
	if err != nil {
		return nil, friendly(err)
	}
	defer cur.Close(ctx)
	var out []IndexInfo
	for cur.Next(ctx) {
		out = append(out, indexInfo(slices.Clone(cur.Current)))
	}
	if err := cur.Err(); err != nil {
		return nil, friendly(err)
	}
	return out, nil
}

func indexInfo(spec bson.Raw) IndexInfo {
	var ix IndexInfo
	elems, _ := spec.Elements()
	for _, e := range elems {
		v := e.Value()
		switch e.Key() {
		case "name":
			ix.Name, _ = v.StringValueOK()
		case "key":
			doc, _ := v.DocumentOK()
			keys, _ := doc.Elements()
			for _, k := range keys {
				ix.Keys = append(ix.Keys, IndexKey{Field: k.Key(), Dir: rawString(k.Value())})
			}
		case "unique":
			n, _ := v.AsInt64OK() // old servers stored unique: 1
			b, _ := v.BooleanOK()
			ix.Unique = b || n != 0
		case "expireAfterSeconds":
			if n, ok := v.AsInt64OK(); ok {
				ix.TTL = &n
			}
		case "v", "ns": // index format version, namespace
		default:
			ix.Options = append(ix.Options, e)
		}
	}
	return ix
}

func rawString(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeString:
		return v.StringValue()
	case bson.TypeInt32:
		return fmt.Sprint(v.Int32())
	case bson.TypeInt64:
		return fmt.Sprint(v.Int64())
	case bson.TypeDouble:
		return fmt.Sprint(v.Double())
	}
	return v.String()
}

func (cl *Client) Find(ctx context.Context, db, coll string, q FindQuery) ([]bson.Raw, error) {
	if err := CheckFilter(q.Filter); err != nil {
		return nil, err
	}
	// find projections accept aggregation expressions, so they are checked too
	if err := CheckFilter(q.Projection); err != nil {
		return nil, err
	}
	if err := CheckFilter(q.Sort); err != nil {
		return nil, err
	}
	if q.Limit <= 0 || q.Limit > MaxLimit {
		return nil, fmt.Errorf("limit must be between 1 and %d", MaxLimit)
	}
	// A sort without an index must not spill to disk on the server (MongoDB
	// 6.0+ allows it by default): it fails with a clear message instead.
	fo := options.Find().SetLimit(q.Limit).SetAllowDiskUse(false)
	if q.Skip > 0 {
		fo.SetSkip(q.Skip)
	}
	if len(q.Sort) > 0 {
		fo.SetSort(q.Sort)
	}
	if len(q.Projection) > 0 {
		fo.SetProjection(q.Projection)
	}
	filter := q.Filter
	if filter == nil {
		filter = bson.D{}
	}
	cur, err := cl.c.Database(db).Collection(coll).Find(ctx, filter, fo)
	if err != nil {
		return nil, friendly(err)
	}
	defer cur.Close(ctx)
	var out []bson.Raw
	size := 0
	for cur.Next(ctx) {
		out = append(out, slices.Clone(cur.Current))
		if size += len(cur.Current); q.MaxBytes > 0 && size > q.MaxBytes {
			break
		}
	}
	if err := cur.Err(); err != nil {
		return nil, friendly(err)
	}
	return out, nil
}

func (cl *Client) Count(ctx context.Context, db, coll string, filter bson.D) (int64, error) {
	if err := CheckFilter(filter); err != nil {
		return 0, err
	}
	if filter == nil {
		filter = bson.D{}
	}
	n, err := cl.c.Database(db).Collection(coll).CountDocuments(ctx, filter)
	return n, friendly(err)
}

func (cl *Client) EstimatedCount(ctx context.Context, db, coll string) (int64, error) {
	n, err := cl.c.Database(db).Collection(coll).EstimatedDocumentCount(ctx)
	return n, friendly(err)
}

// Sample returns up to n documents for schema inference: the first n/2 and
// the last n/2 by _id. ($sample is an aggregation stage and aggregation is
// not used at all.)
// SampleBytes bounds what Sample reads: large documents mean fewer samples,
// not hundreds of megabytes in memory.
const SampleBytes = 16 << 20

func (cl *Client) Sample(ctx context.Context, db, coll string, n int) ([]bson.Raw, error) {
	half := int64(max(n/2, 1))
	first, err := cl.Find(ctx, db, coll, FindQuery{Sort: bson.D{{Key: "_id", Value: 1}}, Limit: half, MaxBytes: SampleBytes / 2})
	if err != nil {
		return nil, err
	}
	last, err := cl.Find(ctx, db, coll, FindQuery{Sort: bson.D{{Key: "_id", Value: -1}}, Limit: half, MaxBytes: SampleBytes / 2})
	if err != nil {
		return nil, err
	}
	return append(first, last...), nil
}

// MaxLimit caps a single page.
const MaxLimit = 2000

// ---------------------------------------------------------------- filter guard

var ErrForbiddenOperator = errors.New("read-only guard: operator not allowed")

// server-side JavaScript and similar operators are never allowed.
var forbiddenOps = map[string]bool{"$where": true, "$function": true, "$accumulator": true, "$expr": true}

// CheckFilter rejects forbidden operators at any depth. It checks the BSON
// that would be sent, not the Go values, so no Go type (map, struct, raw
// document, nested slice …) can carry an operator past it.
func CheckFilter(d bson.D) error {
	if len(d) == 0 {
		return nil
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrForbiddenOperator, err)
	}
	return checkRaw(raw)
}

func checkRaw(doc bson.Raw) error {
	elems, err := doc.Elements()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrForbiddenOperator, err)
	}
	for _, e := range elems {
		if forbiddenOps[e.Key()] {
			return fmt.Errorf("%w: %s", ErrForbiddenOperator, e.Key())
		}
		v := e.Value()
		switch v.Type {
		case bson.TypeEmbeddedDocument:
			err = checkRaw(v.Document())
		case bson.TypeArray:
			err = checkRaw(bson.Raw(v.Array()))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ErrTimeout marks an operation stopped by its deadline, whether the client
// noticed first or the server answered with MaxTimeMSExpired.
var ErrTimeout = errors.New("timed out")

func friendly(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case mongo.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	var ce mongo.CommandError
	if errors.As(err, &ce) {
		switch ce.Code {
		case 292: // QueryExceededMemoryLimitNoDiskUseAllowed
			return fmt.Errorf("sort exceeded the server's memory limit: no index covers the sort (allowDiskUse is off to protect the server)")
		case 13:
			return fmt.Errorf("not authorized: %s", ce.Message)
		}
	}
	return err
}
