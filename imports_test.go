package mongodiode_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestReadOnlyArchitecture enforces the read-only guarantee:
//   - the client package go.mongodb.org/mongo-driver/v2/mongo (and its
//     options/readpref subpackages) may only be imported by internal/readonly
//     and the test-only helper internal/testdb (bson is fine anywhere)
//   - internal/testdb may only be imported from _test.go files
//   - internal/readonly never calls a write method, and RunCommand appears
//     exactly once (the allow-listed adminCommand)
func TestReadOnlyArchitecture(t *testing.T) {
	writeCalls := []string{"InsertOne", "InsertMany", "UpdateOne", "UpdateMany", "UpdateByID", "ReplaceOne",
		"DeleteOne", "DeleteMany", "Drop", "CreateOne", "CreateMany", "DropOne", "DropAll", "Aggregate",
		"BulkWrite", "FindOneAndUpdate", "FindOneAndReplace", "FindOneAndDelete", "Watch", "CreateCollection",
		"CreateView", "RunCommandCursor"}
	runCommands := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		isTest := strings.HasSuffix(path, "_test.go")
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(p, "go.mongodb.org/mongo-driver/v2/mongo") && dir != "internal/readonly" && dir != "internal/testdb" {
				t.Errorf("%s imports %s — only internal/readonly may use the Mongo client", path, p)
			}
			if p == "github.com/theduman/mongodiode/internal/testdb" && !isTest {
				t.Errorf("%s imports testdb from non-test code", path)
			}
		}
		if dir != "internal/readonly" || isTest {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			for _, w := range writeCalls {
				if sel.Sel.Name == w {
					t.Errorf("%s: write call %s in readonly package", path, w)
				}
			}
			if sel.Sel.Name == "RunCommand" {
				runCommands++
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if runCommands != 1 {
		t.Errorf("RunCommand must appear exactly once in internal/readonly (adminCommand), found %d", runCommands)
	}
}

// TestReadonlyCallsAreAllowListed: every method called in internal/readonly
// (outside package functions like fmt.X or options.X) is on this list of
// reads, BSON accessors and client setup. Any new call, e.g. a write that
// TestReadOnlyArchitecture does not know by name, fails here until it is
// reviewed and added.
func TestReadonlyCallsAreAllowListed(t *testing.T) {
	allowed := map[string]bool{
		// client setup
		"ApplyURI": true, "SetAppName": true, "SetConnectTimeout": true, "SetReadPreference": true, "Mode": true,
		"SetServerSelectionTimeout": true, "SetTLSConfig": true, "Validate": true, "AppendCertsFromPEM": true,
		"Ping": true, "Disconnect": true, "Close": true,
		// TLS chain check for tlsAllowInvalidHostnames (x509, no database access)
		"AddCert": true, "Verify": true, "AllowInvalidHostnames": true, "AllowInvalidCertificates": true,
		// reads
		"Database": true, "Collection": true, "Indexes": true, "ListDatabases": true,
		"ListCollectionSpecifications": true, "List": true, // indexes
		"Find":           true,
		"CountDocuments": true, "EstimatedDocumentCount": true, "SetLimit": true, "SetProjection": true,
		"SetSkip": true, "SetSort": true, "SetAllowDiskUse": true, "Next": true, "Err": true,
		"RunCommand": true, // only via adminCommand's allow-list (TestReadOnlyArchitecture)
		// BSON accessors
		"Array": true, "ArrayOK": true, "AsInt64OK": true, "BooleanOK": true, "Document": true, "DocumentOK": true, "Double": true,
		"Elements": true, "Int32": true, "Int64": true, "Key": true, "Lookup": true, "Raw": true, "String": true,
		"StringValue": true, "StringValueOK": true, "Value": true, "Values": true,
		// own helpers
		"adminCommand": true, "init": true,
	}
	files, _ := filepath.Glob("internal/readonly/*.go")
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		pkgs := map[string]bool{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			name := p[strings.LastIndex(p, "/")+1:]
			if imp.Name != nil {
				name = imp.Name.Name
			}
			pkgs[name] = true
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && pkgs[id.Name] {
				return true // package function, e.g. options.Find()
			}
			if !allowed[sel.Sel.Name] {
				t.Errorf("%s: %s is not on the read-only allow-list", fset.Position(call.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}
