package filter

import (
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func ext(t *testing.T, d bson.D) string {
	t.Helper()
	b, err := bson.MarshalExtJSON(d, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseShellSyntax(t *testing.T) {
	cases := map[string]string{
		``:                                    `{}`,
		`{}`:                                  `{}`,
		`{status: 'paid', total: {$gt: 100}}`: `{"status":"paid","total":{"$gt":100}}`,
		`status: "paid"`:                      `{"status":"paid"}`,
		`{"items.sku": "A", n: -1.5,}`:        `{"items.sku":"A","n":-1.5}`,
		`{_id: ObjectId("6751a0c2e4b0a1b2c3d4e5f6")}`:             `{"_id":{"$oid":"6751a0c2e4b0a1b2c3d4e5f6"}}`,
		`{at: {$gte: ISODate("2026-12-05")}}`:                     `{"at":{"$gte":{"$date":"2026-12-05T00:00:00Z"}}}`,
		`{at: new Date('2026-12-05T10:30:00Z')}`:                  `{"at":{"$date":"2026-12-05T10:30:00Z"}}`,
		`{name: /^ab\/c[/]/i}`:                                    `{"name":{"$regularExpression":{"pattern":"^ab\\/c[/]","options":"i"}}}`,
		`{n: NumberLong("9000000000"), d: NumberDecimal("1.10")}`: `{"n":9000000000,"d":{"$numberDecimal":"1.10"}}`,
		`{a: {$in: [1, 'x', null, true]}}`:                        `{"a":{"$in":[1,"x",null,true]}}`,
		`{"_id": {"$oid": "6751a0c2e4b0a1b2c3d4e5f6"}}`:           `{"_id":{"$oid":"6751a0c2e4b0a1b2c3d4e5f6"}}`,
		`{s: 'it\'s'}`: `{"s":"it's"}`,
	}
	for in, want := range cases {
		d, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%s): %v", in, err)
			continue
		}
		if got := ext(t, d); got != want {
			t.Errorf("Parse(%s)\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{`{status: paid}`, `{a: 'x}`, `{a: ObjectId("123")}`, `{a: 1`, `{a: foo()}`, `{a: ISODate("yesterday")}`, `{a: /x}`, `{a: {b: 1}`, `{a: 1}}`, `{a: [1}`, `{a: 1}, $where: "x"`, `{a: 1} {b: 2}`} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%s) should fail", in)
		}
	}
}

// Nested documents come back as bson.D / bson.A, so the read-only guard can
// walk them (see readonly.CheckFilter).
func TestParseNestedTypes(t *testing.T) {
	d, err := Parse(`{$or: [{a: {$where: "x"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	arr, ok := d[0].Value.(bson.A)
	if !ok {
		t.Fatalf("array type %T", d[0].Value)
	}
	inner, ok := arr[0].(bson.D)
	if !ok {
		t.Fatalf("doc type %T", arr[0])
	}
	if _, ok := inner[0].Value.(bson.D); !ok {
		t.Fatalf("nested doc type %T", inner[0].Value)
	}
}

func TestValueAndAddCondition(t *testing.T) {
	raw, _ := bson.Marshal(bson.D{{Key: "s", Value: `a"b`}, {Key: "n", Value: int32(5)}, {Key: "f", Value: 2.5},
		{Key: "b", Value: true}, {Key: "z", Value: nil}})
	doc := bson.Raw(raw)
	want := map[string]string{"s": `"a\"b"`, "n": "5", "f": "2.5", "b": "true", "z": "null"}
	for k, w := range want {
		if got, ok := Value(doc.Lookup(k)); !ok || got != w {
			t.Errorf("Value(%s) = %s want %s", k, got, w)
		}
	}
	steps := []struct{ q, k, v, want string }{
		{"", "status", `"paid"`, `{status: "paid"}`},
		{`{status: "paid"}`, "meta.src", `"web"`, `{status: "paid", "meta.src": "web"}`},
		{`{status: "paid"}`, "status", `"new"`, `{$and: [{status: "paid"}, {status: "new"}]}`},
		{`status: 1`, "status", `2`, `{$and: [{status: 1}, {status: 2}]}`},
	}
	for _, s := range steps {
		got := AddCondition(s.q, s.k, s.v)
		if got != s.want {
			t.Errorf("AddCondition(%q,%q) = %s want %s", s.q, s.k, got, s.want)
		}
		if _, err := Parse(got); err != nil {
			t.Errorf("result must parse: %s: %v", got, err)
		}
	}
	// round trip of a written ObjectId / date value
	oid := bson.NewObjectID()
	raw, _ = bson.Marshal(bson.D{{Key: "o", Value: oid}, {Key: "t", Value: bson.DateTime(1764930600123)}})
	for _, k := range []string{"o", "t"} {
		v := bson.Raw(raw).Lookup(k)
		txt, _ := Value(v)
		d, err := Parse("{x: " + txt + "}")
		if err != nil {
			t.Fatalf("%s: %v", txt, err)
		}
		back, _ := bson.Marshal(d)
		if !bson.Raw(back).Lookup("x").Equal(v) {
			t.Errorf("round trip %s", txt)
		}
	}
}

func TestParseSort(t *testing.T) {
	ok := map[string]string{
		"":                      "",
		"{}":                    "",
		"{total: -1}":           "total-",
		"{status: 1, _id: 1}":   "status+,_id+",
		"{a: 1, b: -1}":         "a+,b-",
		"{a: 1, _id: -1, b: 1}": "a+,_id-", // keys after _id cannot matter
		"{_id: -1}":             "_id-",
		"{'meta.src': 1.0}":     "meta.src+",
	}
	for in, want := range ok {
		keys, err := ParseSort(in)
		if err != nil || keyString(keys) != want {
			t.Errorf("ParseSort(%q) = %q %v, want %q", in, keyString(keys), err, want)
		}
	}
	for _, in := range []string{"{a: 2}", "{a: 'x'}", "{$natural: 1}", "{a: 1, a: -1}"} {
		if _, err := ParseSort(in); err == nil {
			t.Errorf("ParseSort(%q) should fail", in)
		}
	}
	if got := keyString(PagingKeys(nil)); got != "_id+" {
		t.Errorf("default paging keys: %s", got)
	}
	if got := keyString(PagingKeys([]SortKey{{"a", false}, {"b", true}})); got != "a+,b-,_id-" {
		t.Errorf("paging keys: %s", got)
	}
	for in, want := range map[string]string{"{total: -1}": "{total: -1}", "{}": "", "{_id: 1}": "", "{'meta.src': 1, b: -1}": `{"meta.src": 1, b: -1}`} {
		keys, _ := ParseSort(in)
		if got := FormatSort(keys); got != want {
			t.Errorf("FormatSort(%s) = %q, want %q", in, got, want)
		}
	}
}

func keyString(keys []SortKey) string {
	var parts []string
	for _, k := range keys {
		d := "+"
		if k.Desc {
			d = "-"
		}
		parts = append(parts, k.Field+d)
	}
	return strings.Join(parts, ",")
}

func TestParseProjection(t *testing.T) {
	p, err := ParseProjection(`{name: 1, "meta.src": 1, _id: 0}`, []string{"total", "_id"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.HideID || strings.Join(p.Include, ",") != "name,meta.src" {
		t.Errorf("projection: %+v", p)
	}
	// _id:0 is not sent (paging needs _id); the sort field is added
	if got := ext(t, p.Doc); got != `{"name":1,"meta.src":1,"total":1}` {
		t.Errorf("doc: %s", got)
	}
	p, _ = ParseProjection(`{password: 0}`, nil)
	if !p.Exclude["password"] || len(p.Include) != 0 {
		t.Errorf("exclusion: %+v", p)
	}
	if _, err := ParseProjection(`{meta: 0}`, []string{"a", "meta.src"}); err == nil {
		t.Errorf("excluding a sort field must fail")
	}
	if p, _ := ParseProjection(`{meta: 1}`, []string{"meta.src"}); len(p.Doc) != 1 {
		t.Errorf("sort field covered by its parent must not be added: %v", p.Doc)
	}
	if p, err := ParseProjection("", []string{"x"}); err != nil || p.Doc != nil {
		t.Errorf("empty projection")
	}
}

func rv(t *testing.T, v any) Bound {
	t.Helper()
	typ, raw, err := bson.MarshalValue(v)
	if err != nil {
		t.Fatal(err)
	}
	return Bound{V: bson.RawValue{Type: typ, Value: raw}, Has: true}
}

func TestAfter(t *testing.T) {
	id := bson.NewObjectID()
	idb := rv(t, id)
	oid := `{"$oid":"` + id.Hex() + `"}`
	idAsc := PagingKeys(nil)
	if got := ext(t, After(idAsc, []Bound{idb}, true)); got != `{"_id":{"$gt":`+oid+`}}` {
		t.Errorf("_id asc forward: %s", got)
	}
	if got := ext(t, After([]SortKey{{"_id", true}}, []Bound{idb}, true)); got != `{"_id":{"$lt":`+oid+`}}` {
		t.Errorf("_id desc forward: %s", got)
	}
	score := PagingKeys([]SortKey{{"score", false}})
	five := rv(t, int32(5))
	got := ext(t, After(score, []Bound{five, idb}, true))
	if got != `{"$or":[{"score":{"$gt":5}},{"score":5,"_id":{"$gt":`+oid+`}}]}` {
		t.Errorf("field asc forward: %s", got)
	}
	got = ext(t, After(score, []Bound{five, idb}, false))
	if !strings.Contains(got, `{"score":null}`) || !strings.Contains(got, `{"score":5,"_id":{"$lt":`) {
		t.Errorf("backward must include nulls: %s", got)
	}
	got = ext(t, After(score, []Bound{{}, idb}, true))
	if got != `{"$or":[{"score":{"$exists":true,"$ne":null}},{"score":null,"_id":{"$gt":`+oid+`}}]}` {
		t.Errorf("forward from a null boundary: %s", got)
	}
	got = ext(t, After(score, []Bound{{}, idb}, false))
	if got != `{"score":null,"_id":{"$lt":`+oid+`}}` {
		t.Errorf("backward from a null boundary: %s", got)
	}
	// two keys, mixed directions
	keys := PagingKeys([]SortKey{{"status", false}, {"total", true}})
	got = ext(t, After(keys, []Bound{rv(t, "paid"), rv(t, 10.5), idb}, true))
	want := `{"$or":[{"status":{"$gt":"paid"}},` +
		`{"status":"paid","$or":[{"total":{"$lt":10.5}},{"total":null}]},` +
		`{"status":"paid","total":10.5,"_id":{"$lt":` + oid + `}}]}`
	if got != want {
		t.Errorf("two keys:\n got %s\nwant %s", got, want)
	}
}
