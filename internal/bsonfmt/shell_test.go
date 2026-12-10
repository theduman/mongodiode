package bsonfmt

import (
	"math"
	"strings"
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

func TestDocShellRefs(t *testing.T) {
	doc, _ := bson.Marshal(bson.D{
		{Key: "_id", Value: 1},
		{Key: "address", Value: bson.D{{Key: "city", Value: "Izmir"}}},
		{Key: "tags", Value: bson.A{"a", bson.D{{Key: "k", Value: "v"}}}},
		{Key: "empty", Value: bson.D{}},
	})
	s, refs, err := DocShellRefs(doc)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := DocShell(doc)
	if s != plain {
		t.Fatalf("DocShellRefs must print the same text as DocShell:\n%s\n%s", s, plain)
	}
	lines := strings.Split(s, "\n")
	if len(refs) != len(lines) {
		t.Fatalf("%d refs for %d lines", len(refs), len(lines))
	}
	want := []string{"", "_id", "address", "address.city", "", "tags", "tags.0", "tags.1", "tags.1.k", "", "", "empty", ""}
	for i, l := range lines {
		if refs[i].Path != want[i] {
			t.Errorf("line %d %q: path %q, want %q", i, l, refs[i].Path, want[i])
		}
	}
	if refs[3].Value.StringValue() != "Izmir" || refs[1].Value.Int32() != 1 {
		t.Errorf("values: %v %v", refs[3].Value, refs[1].Value)
	}
}

func TestDocShellCut(t *testing.T) {
	doc, _ := bson.Marshal(bson.D{
		{Key: "s", Value: "€€€€"},
		{Key: "short", Value: "ab"},
		{Key: "b", Value: bson.Binary{Subtype: 0, Data: []byte("abcdef")}},
		{Key: "sub", Value: bson.D{{Key: "s", Value: "xyzxyz"}}},
	})
	got, err := DocShellCut(doc, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"s" : "€€€…" /* 12 bytes, cut */`,
		`"short" : "ab"`,
		`"b" : BinData(0, "YWJj…") /* 6 bytes, cut */`,
		`"s" : "xyz…" /* 6 bytes, cut */`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in:\n%s", want, got)
		}
	}
	if full, _ := DocShell(doc); strings.Contains(full, "cut") {
		t.Errorf("DocShell must not cut:\n%s", full)
	}
}
