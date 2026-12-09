package config

import (
	"errors"
	"io/fs"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	conns, err := Parse([]byte(`
connections:
  - name: local
    uri: mongodb://127.0.0.1:27017
  - name: prod
    uri: mongodb://reader@m1.example.com:27017,m2.example.com:27017/?replicaSet=rs0&tls=true
    readPreference: primary
  - name: atlas
    uri: mongodb+srv://u@cluster0.example.net/
`))
	if err != nil {
		t.Fatal(err)
	}
	if conns[0].ReadPreference != "secondaryPreferred" || !conns[0].IsLoopback() || conns[0].TLSRequested() {
		t.Errorf("local: %+v", conns[0])
	}
	if !reflect.DeepEqual(conns[1].Hosts(), []string{"m1.example.com:27017", "m2.example.com:27017"}) {
		t.Errorf("hosts: %v", conns[1].Hosts())
	}
	if conns[1].IsLoopback() || !conns[1].TLSRequested() || conns[1].ReadPreference != "primary" {
		t.Errorf("prod: %+v", conns[1])
	}
	if !conns[2].IsSRV() || !conns[2].TLSRequested() || conns[2].IsLoopback() {
		t.Errorf("atlas: %+v", conns[2])
	}
}

func TestParseErrors(t *testing.T) {
	cases := []string{
		"connections: []",
		"connections:\n  - {uri: 'mongodb://h'}",
		"connections:\n  - {name: a, uri: 'http://h'}",
		"connections:\n  - {name: a, uri: 'mongodb://h', readPreference: fast}",
		"connections:\n  - {name: a, uri: 'mongodb://h'}\n  - {name: a, uri: 'mongodb://h'}",
	}
	for _, in := range cases {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("expected error: %s", in)
		}
	}
}

func TestRedacted(t *testing.T) {
	c := Connection{URI: "mongodb://u:secret@h:27017/?tls=true"}
	if r := c.Redacted(); r != "mongodb://u:xxxxx@h:27017/?tls=true" {
		t.Errorf("%s", r)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	path := t.TempDir() + "/sub/connections.yaml"
	in := []Connection{
		{Name: "local", URI: "mongodb://127.0.0.1:27017", Password: "never-written"},
		{Name: "prod", URI: "mongodb://reader@m1.example.com:27017/?tls=true", ReadPreference: "primary", Database: "shop"},
	}
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "never-written") || strings.Contains(string(data), "password") {
		t.Fatalf("password leaked into the file:\n%s", data)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].ReadPreference != "secondaryPreferred" || got[1].Database != "shop" || got[1].ReadPreference != "primary" {
		t.Fatalf("round trip: %+v", got)
	}
	// Windows has no Unix permission bits (the user profile's ACLs protect the file)
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v", st.Mode())
	}
	if err := Save(path, append(in, in[0])); err == nil {
		t.Fatal("duplicate names must be refused")
	}
}

func TestURIPasswordWarning(t *testing.T) {
	conns := []Connection{
		{Name: "a", URI: "mongodb://reader@db1:27017"},
		{Name: "b", URI: "mongodb://reader:s3cret@db1:27017,db2:27017/?replicaSet=rs0"},
		{Name: "c", URI: "mongodb://127.0.0.1:27017"},
		{Name: "d", URI: "mongodb+srv://u:p%40ss@cluster.example.com/app"},
	}
	for _, c := range conns {
		if got, want := c.HasURIPassword(), c.Name == "b" || c.Name == "d"; got != want {
			t.Errorf("%s: HasURIPassword = %v", c.Name, got)
		}
	}
	w := URIPasswordWarning(conns)
	if !strings.Contains(w, "b, d") || strings.Contains(w, "s3cret") || !strings.Contains(w, "passwd") {
		t.Errorf("warning: %q", w)
	}
	if URIPasswordWarning(conns[:1]) != "" {
		t.Error("no password, no warning")
	}
}

// Deleting the last connection removes the file, so the next start is like
// the first one (an empty list would be refused by Load).
func TestSaveNoConnectionsRemovesFile(t *testing.T) {
	path := t.TempDir() + "/connections.yaml"
	if err := Save(path, []Connection{{Name: "local", URI: "mongodb://127.0.0.1:27017"}}); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("want no file, got %v", err)
	}
	if err := Save(path, nil); err != nil {
		t.Fatalf("no file to remove: %v", err)
	}
}

func TestAllowInvalidHostnames(t *testing.T) {
	cases := map[string]bool{
		"mongodb://h:27017":           false,
		"mongodb://h:27017/?tls=true": false,
		"mongodb://h:27017/?tls=true&tlsAllowInvalidHostnames=true":        true,
		"mongodb://h:27017/?tlsallowinvalidhostnames=true":                 true,
		"mongodb://h:27017/?tlsAllowInvalidHostnames=false":                false,
		"mongodb://a:1,b:2/db?replicaSet=rs&tlsAllowInvalidHostnames=true": true,
	}
	for uri, want := range cases {
		if got := (Connection{URI: uri}).AllowInvalidHostnames(); got != want {
			t.Errorf("%s: got %v, want %v", uri, got, want)
		}
	}
}

func TestAllowInvalidCertificates(t *testing.T) {
	cases := map[string]bool{
		"mongodb://h:27017/?tls=true":                                  false,
		"mongodb://h:27017/?tls=true&tlsAllowInvalidCertificates=true": true,
		"mongodb://h:27017/?tlsallowinvalidcertificates=true":          true,
		"mongodb://h:27017/?tlsAllowInvalidCertificates=false":         false,
	}
	for uri, want := range cases {
		if got := (Connection{URI: uri}).AllowInvalidCertificates(); got != want {
			t.Errorf("%s: got %v, want %v", uri, got, want)
		}
	}
}
