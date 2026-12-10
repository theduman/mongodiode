// Package testdb prepares throw-away test data on LOCAL MongoDB servers only:
//   - a local Docker container on 127.0.0.1:27017 (no auth):
//     only databases named apptest_<random> are created and dropped
//   - temporary containers started from the already-pulled mongo:8.0 image
//     (--pull=never, --rm) for replica-set and auth tests
//
// It is the only code that writes to MongoDB and it is only imported from
// _test.go files (enforced by imports_test.go).
package testdb

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/theduman/mongodiode/internal/config"
)

const (
	devURI = "mongodb://127.0.0.1:27017/?directConnection=true"
	image  = "mongo:8.0"
)

type Env struct {
	DB     string
	URI    string // URI of the server holding DB
	Client *mongo.Client
}

func randSuffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func connect(t testing.TB, uri string) *mongo.Client {
	t.Helper()
	opts := options.Client().ApplyURI(uri).SetServerSelectionTimeout(3 * time.Second).SetConnectTimeout(3 * time.Second)
	for _, h := range opts.Hosts {
		host, _, _ := net.SplitHostPort(h)
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			t.Fatalf("testdb: only loopback hosts are allowed, got %s", h)
		}
	}
	c, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// New creates apptest_<rand> on the dev server and seeds it. Skips when the
// local server is not reachable.
func New(t testing.TB) *Env {
	t.Helper()
	c := connect(t, devURI)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Ping(ctx, nil); err != nil {
		_ = c.Disconnect(context.Background())
		if os.Getenv("MONGODIODE_REQUIRE_DB") != "" { // set in CI: a skip must not pass as green
			t.Fatalf("local Mongo (127.0.0.1:27017) is not reachable and MONGODIODE_REQUIRE_DB is set: %v", err)
		}
		t.Skipf("SKIPPED: local Mongo (127.0.0.1:27017) is not reachable: %v", err)
	}
	e := &Env{DB: "apptest_" + randSuffix(), URI: devURI, Client: c}
	t.Cleanup(func() {
		_ = c.Database(e.DB).Drop(context.Background())
		_ = c.Disconnect(context.Background())
	})
	Seed(t, c.Database(e.DB))
	return e
}

func (e *Env) Conn(name string) config.Connection {
	return config.Connection{Name: name, URI: e.URI, ReadPreference: "secondaryPreferred", Database: e.DB}
}

// Seed fills users, orders (nested items, missing fields, nulls, mixed types)
// and products.
func Seed(t testing.TB, db *mongo.Database) {
	t.Helper()
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	var users []any
	var userIDs []bson.ObjectID
	for i := 1; i <= 200; i++ {
		id := bson.NewObjectIDFromTimestamp(base.Add(time.Duration(i) * time.Minute))
		userIDs = append(userIDs, id)
		u := bson.D{{Key: "_id", Value: id}, {Key: "email", Value: fmt.Sprintf("user%d@example.com", i)},
			{Key: "name", Value: fmt.Sprintf("User %d", i)},
			{Key: "createdAt", Value: bson.NewDateTimeFromTime(base.Add(time.Duration(i) * time.Hour))},
			{Key: "address", Value: bson.D{{Key: "city", Value: []string{"Zürich", "Berlin", "Lisbon"}[i%3]}, {Key: "zip", Value: fmt.Sprint(34000 + i)}}}}
		if i%7 != 0 {
			u = append(u, bson.E{Key: "bio", Value: fmt.Sprintf("Line 1\nLine 2 — user %d", i)})
		}
		if i%5 == 0 {
			u = append(u, bson.E{Key: "phone", Value: nil})
		}
		users = append(users, u)
	}
	mustInsert(t, db.Collection("users"), users)

	var orders []any
	statuses := []string{"new", "paid", "shipped", "cancelled"}
	for i := 1; i <= 1000; i++ {
		o := bson.D{
			{Key: "_id", Value: bson.NewObjectIDFromTimestamp(base.Add(time.Duration(i) * time.Second))},
			{Key: "userId", Value: userIDs[i%200]},
			{Key: "status", Value: statuses[i%4]},
			{Key: "createdAt", Value: bson.NewDateTimeFromTime(base.Add(time.Duration(i) * time.Minute))},
			{Key: "items", Value: bson.A{
				bson.D{{Key: "sku", Value: fmt.Sprintf("ABC-%d", i%10)}, {Key: "qty", Value: int32(1 + i%3)}},
				bson.D{{Key: "sku", Value: "XYZ-9"}, {Key: "qty", Value: int32(1)}},
			}},
		}
		switch {
		case i%10 == 0: // no total at all
		case i%25 == 0:
			o = append(o, bson.E{Key: "total", Value: "N/A"}) // mixed types in one field
		default:
			o = append(o, bson.E{Key: "total", Value: float64(i*37%2000) + 0.5})
		}
		orders = append(orders, o)
	}
	mustInsert(t, db.Collection("orders"), orders)
	_, err := db.Collection("orders").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "status", Value: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	mustInsert(t, db.Collection("products"), []any{
		bson.D{{Key: "sku", Value: "ABC-1"}, {Key: "name", Value: "Pen"}, {Key: "price", Value: bson.NewDecimal128(1250, 0)}, {Key: "tags", Value: bson.A{"office", "school"}}},
		bson.D{{Key: "sku", Value: "XYZ-9"}, {Key: "name", Value: "Café bag"}, {Key: "active", Value: true}},
	})
}

func mustInsert(t testing.TB, c *mongo.Collection, docs []any) {
	t.Helper()
	if _, err := c.InsertMany(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
}

// SeedBig inserts n documents into bigcoll: indexed "status", non-indexed
// "score", nested "meta", some documents without "score".
func SeedBig(t testing.TB, db *mongo.Database, n int) {
	t.Helper()
	ctx := context.Background()
	coll := db.Collection("bigcoll")
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const batch = 20000
	statuses := []string{"new", "paid", "shipped", "cancelled"}
	for start := 0; start < n; start += batch {
		docs := make([]any, 0, batch)
		for i := start; i < min(start+batch, n); i++ {
			d := bson.D{
				{Key: "_id", Value: bson.NewObjectIDFromTimestamp(base.Add(time.Duration(i) * time.Second))},
				{Key: "seq", Value: int64(i)},
				{Key: "status", Value: statuses[i%4]},
				{Key: "meta", Value: bson.D{{Key: "src", Value: "seed"}, {Key: "n", Value: int32(i % 100)}}},
			}
			if i%9 != 0 {
				d = append(d, bson.E{Key: "score", Value: int32(i % 1000)})
			}
			docs = append(docs, d)
		}
		if _, err := coll.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "status", Value: 1}}}); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------- temp servers

type Server struct {
	URI       string
	Container string
	CAFile    string // TLSServer only: PEM of the CA that signed the server certificate
}

func docker(args ...string) (string, error) {
	out, err := exec.Command("docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// startContainer runs mongo:8.0 (no pull) on 127.0.0.1:port with extra
// docker run flags (env, mounts) and extra mongod args.
func startContainer(t testing.TB, port int, runFlags []string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("SKIPPED: no docker CLI")
	}
	name := fmt.Sprintf("apptest-mongo-%d-%s", port, randSuffix())
	run := []string{"run", "-d", "--rm", "--pull=never", "--name", name, "-p", fmt.Sprintf("127.0.0.1:%d:%d", port, port)}
	run = append(run, runFlags...)
	run = append(run, image, "--port", fmt.Sprint(port), "--bind_ip_all")
	run = append(run, args...)
	if out, err := docker(run...); err != nil {
		t.Skipf("SKIPPED: cannot start a temporary Mongo container: %v %s", err, out)
	}
	t.Cleanup(func() { _, _ = docker("rm", "-f", name) })
	return name
}

func waitPing(t testing.TB, uri string) *mongo.Client {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		c := connect(t, uri)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := c.Ping(ctx, nil)
		cancel()
		if err == nil {
			return c
		}
		_ = c.Disconnect(context.Background())
		if time.Now().After(deadline) {
			t.Fatalf("temp mongo did not start: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// ReplicaSet starts a single-member replica set rs0 on 127.0.0.1:37017,
// seeds apptest_rs and returns its URI (with replicaSet=rs0).
func ReplicaSet(t testing.TB) Server {
	t.Helper()
	const port = 37017
	name := startContainer(t, port, nil, "--replSet", "rs0")
	direct := fmt.Sprintf("mongodb://127.0.0.1:%d/?directConnection=true", port)
	c := waitPing(t, direct)
	cfg := bson.D{{Key: "_id", Value: "rs0"}, {Key: "members", Value: bson.A{
		bson.D{{Key: "_id", Value: 0}, {Key: "host", Value: fmt.Sprintf("127.0.0.1:%d", port)}},
	}}}
	if err := c.Database("admin").RunCommand(context.Background(), bson.D{{Key: "replSetInitiate", Value: cfg}}).Err(); err != nil {
		t.Fatalf("replSetInitiate: %v", err)
	}
	_ = c.Disconnect(context.Background())
	uri := fmt.Sprintf("mongodb://127.0.0.1:%d/?replicaSet=rs0", port)
	deadline := time.Now().Add(60 * time.Second)
	for {
		rc := connect(t, uri)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := rc.Database("apptest_rs").Collection("probe").InsertOne(ctx, bson.D{{Key: "x", Value: 1}})
		cancel()
		if err == nil {
			Seed(t, rc.Database("apptest_rs"))
			_ = rc.Disconnect(context.Background())
			break
		}
		_ = rc.Disconnect(context.Background())
		if time.Now().After(deadline) {
			t.Fatalf("replica set never elected a primary: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	return Server{URI: uri, Container: name}
}

// AuthServer starts mongod with --auth on 127.0.0.1:37018, seeds apptest_auth
// and creates a read-only user. It returns the reader's URI and password.
func AuthServer(t testing.TB) (Server, string, string) {
	t.Helper()
	const port = 37018
	name := startContainer(t, port, []string{"-e", "MONGO_INITDB_ROOT_USERNAME=admin", "-e", "MONGO_INITDB_ROOT_PASSWORD=adminpw"})
	admin := waitPing(t, fmt.Sprintf("mongodb://admin:adminpw@127.0.0.1:%d/?authSource=admin&directConnection=true", port))
	defer admin.Disconnect(context.Background())
	Seed(t, admin.Database("apptest_auth"))
	pw := "pw_" + randSuffix()
	err := admin.Database("admin").RunCommand(context.Background(), bson.D{
		{Key: "createUser", Value: "reader"}, {Key: "pwd", Value: pw},
		{Key: "roles", Value: bson.A{bson.D{{Key: "role", Value: "read"}, {Key: "db", Value: "apptest_auth"}}}},
	}).Err()
	if err != nil {
		t.Fatalf("createUser: %v", err)
	}
	return Server{URI: fmt.Sprintf("mongodb://reader@127.0.0.1:%d/apptest_auth?authSource=admin&directConnection=true", port), Container: name}, "reader", pw
}

// CreateIndex adds an index on an apptest collection (test setup only).
func (e *Env) CreateIndex(t testing.TB, coll string, keys bson.D) {
	t.Helper()
	if _, err := e.Client.Database(e.DB).Collection(coll).Indexes().CreateOne(context.Background(), mongo.IndexModel{Keys: keys}); err != nil {
		t.Fatal(err)
	}
}

// TLSServer starts mongod with requireTLS on 127.0.0.1:37019. Its certificate
// is signed by a throw-away CA (Server.CAFile) and names only
// mongo.example.internal, so connecting to 127.0.0.1 never matches the host
// name. The URI has no TLS options.
func TLSServer(t testing.TB) Server {
	t.Helper()
	const port = 37019
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	caCert, caKey := newCert(t, "apptest CA", nil, nil, nil)
	srvCert, srvKey := newCert(t, "mongo.example.internal", []string{"mongo.example.internal"}, caCert, caKey)
	keyDER, err := x509.MarshalPKCS8PrivateKey(srvKey)
	if err != nil {
		t.Fatal(err)
	}
	// mongod runs as another user in the container: the throw-away key must
	// be world-readable.
	writePEM(t, filepath.Join(dir, "server.pem"), 0o644,
		&pem.Block{Type: "CERTIFICATE", Bytes: srvCert.Raw},
		&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	caFile := filepath.Join(dir, "ca.pem")
	writePEM(t, caFile, 0o644, &pem.Block{Type: "CERTIFICATE", Bytes: caCert.Raw})
	name := startContainer(t, port, []string{"-v", dir + ":/certs:ro"},
		"--tlsMode", "requireTLS", "--tlsCertificateKeyFile", "/certs/server.pem",
		"--tlsCAFile", "/certs/ca.pem", "--tlsAllowConnectionsWithoutCertificates")
	uri := fmt.Sprintf("mongodb://127.0.0.1:%d/?directConnection=true", port)
	c := waitPing(t, uri+"&tls=true&tlsInsecure=true")
	_ = c.Disconnect(context.Background())
	return Server{URI: uri, Container: name, CAFile: caFile}
}

// OtherCAFile writes a CA that signed nothing the test servers use.
func OtherCAFile(t testing.TB) string {
	t.Helper()
	cert, _ := newCert(t, "other CA", nil, nil, nil)
	p := filepath.Join(t.TempDir(), "other-ca.pem")
	writePEM(t, p, 0o600, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	return p
}

// newCert makes a CA (parent nil) or a server certificate signed by parent.
func newCert(t testing.TB, cn string, dns []string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: cn}, DNSNames: dns,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if parent == nil {
		tmpl.IsCA, tmpl.BasicConstraintsValid = true, true
		tmpl.KeyUsage, tmpl.ExtKeyUsage = x509.KeyUsageCertSign, nil
		parent, parentKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func writePEM(t testing.TB, path string, mode os.FileMode, blocks ...*pem.Block) {
	t.Helper()
	var data []byte
	for _, b := range blocks {
		data = append(data, pem.EncodeToMemory(b)...)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // umask may have narrowed it
		t.Fatal(err)
	}
}
