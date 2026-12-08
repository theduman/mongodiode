package bsonfmt

import (
	"math"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDocShell(t *testing.T) {
	oid, _ := bson.ObjectIDFromHex("69563791164650dc7e756d0c")
	uid, _ := bson.ObjectIDFromHex("69563808164650dc7e756c45")
	doc, _ := bson.Marshal(bson.D{
		{Key: "_id", Value: oid},
		{Key: "userId", Value: uid},
		{Key: "status", Value: "paid"},
		{Key: "createdAt", Value: bson.NewDateTimeFromTime(time.Date(2026, 1, 1, 9, 1, 0, 0, time.UTC))},
		{Key: "items", Value: bson.A{
			bson.D{{Key: "sku", Value: "ABC-1"}, {Key: "qty", Value: int32(2)}},
			bson.D{{Key: "sku", Value: "XYZ-9"}, {Key: "qty", Value: int32(1)}},
		}},
		{Key: "total", Value: 37.5},
	})
	want := `{
    "_id" : ObjectId("69563791164650dc7e756d0c"),
    "userId" : ObjectId("69563808164650dc7e756c45"),
    "status" : "paid",
    "createdAt" : ISODate("2026-01-01T09:01:00.000+0000"),
    "items" : [
        {
            "sku" : "ABC-1",
            "qty" : 2
        },
        {
            "sku" : "XYZ-9",
            "qty" : 1
        }
    ],
    "total" : 37.5
}`
	got, err := DocShell(doc)
	if err != nil || got != want {
		t.Fatalf("got (%v):\n%s\nwant:\n%s", err, got, want)
	}
}

func TestShellValues(t *testing.T) {
	d128, _ := bson.ParseDecimal128("1.50")
	cases := []struct {
		v    any
		want string
	}{
		{int64(7), "NumberLong(7)"},
		{10.0, "10.0"},
		{1e300, "1e+300"},
		{math.NaN(), "NaN"},
		{d128, `NumberDecimal("1.50")`},
		{nil, "null"},
		{true, "true"},
		{"a \"q\"\n\x01 Café", `"a \"q\"\n\u0001 Café"`},
		{bson.Regex{Pattern: "^a", Options: "i"}, "/^a/i"},
		{bson.Timestamp{T: 5, I: 1}, "Timestamp(5, 1)"},
		{bson.Binary{Subtype: 4, Data: make([]byte, 16)}, `UUID("00000000-0000-0000-0000-000000000000")`},
		{bson.Binary{Subtype: 0, Data: []byte("hi")}, `BinData(0, "aGk=")`},
		{bson.D{}, "{}"},
		{bson.A{}, "[]"},
	}
	for _, c := range cases {
		raw, _ := bson.Marshal(bson.D{{Key: "v", Value: c.v}})
		got, _ := DocShell(raw)
		want := "{\n    \"v\" : " + c.want + "\n}"
		if got != want {
			t.Errorf("%#v:\n got %s\nwant %s", c.v, got, want)
		}
	}
}
