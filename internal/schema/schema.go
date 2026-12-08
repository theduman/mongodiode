// Package schema infers fields and types from a sample of documents.
package schema

import (
	"sort"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/bsonfmt"
)

const MaxDepth = 4

type Field struct {
	Path  string
	Count int            // documents containing the field
	Types map[string]int // type name → occurrences
	order int
}

// Dominant returns the most common non-null type.
func (f Field) Dominant() string {
	best, n := "", -1
	for t, c := range f.Types {
		if t == "null" {
			continue
		}
		if c > n || c == n && t < best {
			best, n = t, c
		}
	}
	if best == "" && f.Types["null"] > 0 {
		return "null"
	}
	return best
}

type Schema struct {
	Docs   int
	Fields []Field
}

// Infer walks the documents. Nested documents become dotted paths; arrays of
// documents contribute their element fields (Mongo queries match array
// elements by the same dotted path).
func Infer(docs []bson.Raw) Schema {
	idx := map[string]*Field{}
	order := 0
	for _, d := range docs {
		seen := map[string]bool{}
		walk(d, "", 0, func(path, typ string) {
			f := idx[path]
			if f == nil {
				f = &Field{Path: path, Types: map[string]int{}, order: order}
				order++
				idx[path] = f
			}
			f.Types[typ]++
			if !seen[path] {
				seen[path] = true
				f.Count++
			}
		})
	}
	s := Schema{Docs: len(docs)}
	for _, f := range idx {
		s.Fields = append(s.Fields, *f)
	}
	sort.Slice(s.Fields, func(i, j int) bool {
		a, b := s.Fields[i], s.Fields[j]
		if a.Path == "_id" || b.Path == "_id" {
			return a.Path == "_id"
		}
		return a.order < b.order
	})
	return s
}

func walk(doc bson.Raw, prefix string, depth int, visit func(path, typ string)) {
	elems, err := doc.Elements()
	if err != nil {
		return
	}
	for _, e := range elems {
		path := e.Key()
		if prefix != "" {
			path = prefix + "." + path
		}
		v := e.Value()
		visit(path, bsonfmt.TypeName(v))
		if depth+1 >= MaxDepth {
			continue
		}
		switch v.Type {
		case bson.TypeEmbeddedDocument:
			walk(v.Document(), path, depth+1, visit)
		case bson.TypeArray:
			vals, _ := v.Array().Values()
			for _, it := range vals {
				if it.Type == bson.TypeEmbeddedDocument {
					walk(it.Document(), path, depth+1, visit)
				}
			}
		}
	}
}

// Types returns path → dominant type, for filter value coercion.
func (s Schema) Types() map[string]string {
	out := map[string]string{}
	for _, f := range s.Fields {
		out[f.Path] = f.Dominant()
	}
	return out
}

// TopLevel returns top-level field names ordered: _id first, then by how
// often they appear (ties: first seen).
func (s Schema) TopLevel() []string {
	var fs []Field
	for _, f := range s.Fields {
		if !strings.Contains(f.Path, ".") {
			fs = append(fs, f)
		}
	}
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Path == "_id" || fs[j].Path == "_id" {
			return fs[i].Path == "_id"
		}
		return fs[i].Count > fs[j].Count
	})
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Path
	}
	return out
}

func (s Schema) Field(path string) (Field, bool) {
	for _, f := range s.Fields {
		if f.Path == path {
			return f, true
		}
	}
	return Field{}, false
}
