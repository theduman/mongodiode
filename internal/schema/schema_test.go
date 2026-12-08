package schema

import (
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func raw(t *testing.T, d bson.D) bson.Raw {
	b, err := bson.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInfer(t *testing.T) {
	docs := []bson.Raw{
		raw(t, bson.D{{Key: "_id", Value: 1}, {Key: "name", Value: "a"}, {Key: "total", Value: 1.5},
			{Key: "items", Value: bson.A{bson.D{{Key: "sku", Value: "x"}}}}, {Key: "addr", Value: bson.D{{Key: "city", Value: "Zürich"}}}}),
		raw(t, bson.D{{Key: "_id", Value: 2}, {Key: "name", Value: "b"}, {Key: "total", Value: "N/A"}}),
		raw(t, bson.D{{Key: "_id", Value: 3}, {Key: "total", Value: 2.5}, {Key: "phone", Value: nil}}),
	}
	s := Infer(docs)
	if s.Docs != 3 {
		t.Errorf("docs %d", s.Docs)
	}
	total, _ := s.Field("total")
	if total.Count != 3 || total.Dominant() != "double" || total.Types["string"] != 1 {
		t.Errorf("total: %+v", total)
	}
	if f, ok := s.Field("items.sku"); !ok || f.Dominant() != "string" {
		t.Errorf("items.sku: %+v %v", f, ok)
	}
	if f, ok := s.Field("addr.city"); !ok || f.Count != 1 {
		t.Errorf("addr.city: %+v", f)
	}
	if f, _ := s.Field("phone"); f.Dominant() != "null" {
		t.Errorf("phone: %+v", f)
	}
	if got := s.TopLevel(); !reflect.DeepEqual(got, []string{"_id", "total", "name", "items", "addr", "phone"}) {
		t.Errorf("top level order: %v", got)
	}
	if s.Types()["_id"] != "int" {
		t.Errorf("types: %v", s.Types())
	}
}
