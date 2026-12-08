package bsonfmt

import (
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func val(t *testing.T, v any) bson.RawValue {
	t.Helper()
	typ, b, err := bson.MarshalValue(v)
	if err != nil {
		t.Fatal(err)
	}
	return bson.RawValue{Type: typ, Value: b}
}

func TestCellAndFull(t *testing.T) {
	oid, _ := bson.ObjectIDFromHex("6751a0c2e4b0a1b2c3d4ee91")
	when := time.Date(2026, 12, 5, 14, 3, 0, 0, time.Local)
	cases := []struct {
		v         any
		cell, typ string
	}{
		{oid, "6751a0c2e4b0a1b2c3d4ee91", "objectId"},
		{bson.NewDateTimeFromTime(when), "2026-12-05 14:03", "date"},
		{bson.D{{Key: "a", Value: 1}, {Key: "b", Value: 2}}, "{…2}", "object"},
		{bson.A{1, 2, 3}, "[3]", "array"},
		{"first\nsecond", "first⏎second", "string"},
		{int32(7), "7", "int"},
		{int64(7), "7", "long"},
		{1.5, "1.5", "double"},
		{true, "true", "bool"},
		{bson.Null{}, "null", "null"},
		{bson.Binary{Subtype: 4, Data: []byte("0123456789abcdef")}, "30313233-3435-3637-3839-616263646566", "uuid"},
	}
	for _, c := range cases {
		v := val(t, c.v)
		if got := Cell(v); got != c.cell {
			t.Errorf("Cell(%v) = %q want %q", c.v, got, c.cell)
		}
		if got := TypeName(v); got != c.typ {
			t.Errorf("TypeName(%v) = %q want %q", c.v, got, c.typ)
		}
	}
	if got := Full(val(t, oid)); got != "6751a0c2e4b0a1b2c3d4ee91" {
		t.Errorf("full oid %q", got)
	}
	d128, _ := bson.ParseDecimal128("12.50")
	if got := Full(val(t, d128)); got != "12.50" {
		t.Errorf("decimal %q", got)
	}
}

func TestJSON(t *testing.T) {
	doc, _ := bson.Marshal(bson.D{{Key: "n", Value: 1}, {Key: "tags", Value: bson.A{"a"}}})
	s, err := DocJSON(doc)
	if err != nil || !strings.Contains(s, `"tags": [`) {
		t.Errorf("%q %v", s, err)
	}
	v, err := ValueJSON(val(t, bson.D{{Key: "city", Value: "Zürich"}}))
	if err != nil || !strings.HasPrefix(v, "{") || !strings.Contains(v, `"city": "Zürich"`) {
		t.Errorf("%q %v", v, err)
	}
	if _, ok := Lookup(doc, "tags.0"); !ok {
		t.Errorf("lookup array element")
	}
}
