// Package filter turns the text typed into the query bar (mongo shell
// syntax: {status: "paid", total: {$gt: 100}}) into BSON, and builds the
// keyset conditions used for paging. Parsing only produces data; the
// readonly package still rejects server-side JavaScript operators.
package filter

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Parse reads a document in mongo shell syntax: unquoted keys, single or
// double quoted strings, trailing commas, /regex/flags and the helpers
// ObjectId(), ISODate(), new Date(), NumberLong(), NumberInt(),
// NumberDecimal(). Extended JSON ({"$oid": …}) works too. Outer braces are
// optional. Empty text is an empty document.
func Parse(text string) (bson.D, error) {
	s := strings.TrimSpace(text)
	if s == "" {
		return bson.D{}, nil
	}
	if !strings.HasPrefix(s, "{") {
		s = "{" + s + "}"
	}
	js, err := toExtJSON(s)
	if err != nil {
		return nil, err
	}
	var d bson.D
	if err := bson.UnmarshalExtJSON([]byte(js), false, &d); err != nil {
		return nil, fmt.Errorf("invalid document: %s", strings.TrimPrefix(err.Error(), "error decoding key "))
	}
	return d, nil
}

type lexer struct {
	s     []rune
	i     int
	out   []string
	stack []rune // open { and [
}

func (l *lexer) peek() rune {
	if l.i < len(l.s) {
		return l.s[l.i]
	}
	return 0
}

func (l *lexer) skipSpace() {
	for l.i < len(l.s) && (l.s[l.i] == ' ' || l.s[l.i] == '\t' || l.s[l.i] == '\n' || l.s[l.i] == '\r') {
		l.i++
	}
}

func (l *lexer) emit(t string) { l.out = append(l.out, t) }

func isIdentStart(r rune) bool {
	return r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
}

func isIdentRune(r rune) bool { return isIdentStart(r) || r == '.' || r >= '0' && r <= '9' }

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// toExtJSON rewrites shell syntax as strict Extended JSON.
func toExtJSON(src string) (string, error) {
	l := &lexer{s: []rune(src)}
	for {
		l.skipSpace()
		if l.i >= len(l.s) {
			break
		}
		r := l.s[l.i]
		if len(l.stack) == 0 && len(l.out) > 0 {
			return "", fmt.Errorf("extra text after the document is closed: %q", string(l.s[l.i:]))
		}
		if r != ':' && r != ',' && r != '}' && r != ']' {
			if err := l.sep(); err != nil {
				return "", err
			}
		}
		switch {
		case r == '{' || r == '[':
			l.stack = append(l.stack, r)
			l.emit(string(r))
			l.i++
		case r == ':':
			l.emit(":")
			l.i++
		case r == '}' || r == ']':
			open := map[rune]rune{'}': '{', ']': '['}[r]
			if len(l.stack) == 0 || l.stack[len(l.stack)-1] != open {
				return "", fmt.Errorf("unmatched '%c'", r)
			}
			l.stack = l.stack[:len(l.stack)-1]
			if n := len(l.out); n > 0 && l.out[n-1] == "," {
				l.out = l.out[:n-1] // trailing comma
			}
			l.emit(string(r))
			l.i++
		case r == ',':
			l.emit(",")
			l.i++
		case r == '"' || r == '\'':
			s, err := l.str()
			if err != nil {
				return "", err
			}
			l.emit(jsonString(s))
		case r == '/':
			re, err := l.regex()
			if err != nil {
				return "", err
			}
			l.emit(re)
		case r == '-' || r == '+' || r == '.' || r >= '0' && r <= '9':
			l.emit(l.number())
		case isIdentStart(r):
			if err := l.ident(); err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("unexpected character: %q", r)
		}
	}
	if n := len(l.stack); n > 0 {
		return "", fmt.Errorf("unclosed '%c' (%d open)", l.stack[n-1], n)
	}
	return strings.Join(l.out, ""), nil
}

// sep refuses a key or value right after another value: the tokens are
// joined, so {a: 1 2} would otherwise read as {a: 12}.
func (l *lexer) sep() error {
	n := len(l.out)
	if n == 0 {
		return nil
	}
	switch l.out[n-1] {
	case "{", "[", ":", ",":
		return nil
	}
	return fmt.Errorf("missing comma before %q", string(l.s[l.i:min(l.i+12, len(l.s))]))
}

// hex4 reads the 4 hex digits of a \u escape at i.
func (l *lexer) hex4(i int) (rune, bool) {
	if i+4 > len(l.s) {
		return 0, false
	}
	n, err := strconv.ParseUint(string(l.s[i:i+4]), 16, 32)
	return rune(n), err == nil
}

func (l *lexer) str() (string, error) {
	q := l.s[l.i]
	l.i++
	var b strings.Builder
	for l.i < len(l.s) {
		r := l.s[l.i]
		l.i++
		switch {
		case r == q:
			return b.String(), nil
		case r == '\\' && l.i < len(l.s):
			e := l.s[l.i]
			l.i++
			switch e {
			case 'n':
				b.WriteRune('\n')
			case 't':
				b.WriteRune('\t')
			case 'r':
				b.WriteRune('\r')
			case 'b':
				b.WriteRune('\b')
			case 'f':
				b.WriteRune('\f')
			case 'u':
				r1, ok := l.hex4(l.i)
				if !ok {
					b.WriteRune(e)
					break
				}
				l.i += 4
				// a character outside the BMP is a UTF-16 pair: \ud83d\ude00
				if utf16.IsSurrogate(r1) && l.i+6 <= len(l.s) && l.s[l.i] == '\\' && l.s[l.i+1] == 'u' {
					if r2, ok := l.hex4(l.i + 2); ok {
						if d := utf16.DecodeRune(r1, r2); d != unicode.ReplacementChar {
							b.WriteRune(d)
							l.i += 6
							break
						}
					}
				}
				b.WriteRune(r1)
			default:
				b.WriteRune(e)
			}
		default:
			b.WriteRune(r)
		}
	}
	return "", errors.New("unclosed string (missing quote)")
}

func (l *lexer) regex() (string, error) {
	l.i++
	var pat strings.Builder
	inClass := false
	for {
		if l.i >= len(l.s) {
			return "", errors.New("unclosed /regex/")
		}
		r := l.s[l.i]
		l.i++
		if r == '\\' && l.i < len(l.s) {
			pat.WriteRune(r)
			pat.WriteRune(l.s[l.i])
			l.i++
			continue
		}
		if r == '[' {
			inClass = true
		} else if r == ']' {
			inClass = false
		} else if r == '/' && !inClass {
			break
		}
		pat.WriteRune(r)
	}
	var flags []rune
	for l.i < len(l.s) && strings.ContainsRune("imsxu", l.s[l.i]) {
		flags = append(flags, l.s[l.i])
		l.i++
	}
	slices.Sort(flags)
	return `{"$regularExpression":{"pattern":` + jsonString(pat.String()) + `,"options":` + jsonString(string(flags)) + `}}`, nil
}

var numRe = regexp.MustCompile(`^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?`)

func (l *lexer) number() string {
	m := numRe.FindString(string(l.s[l.i:]))
	if m == "" {
		m = string(l.s[l.i])
	}
	l.i += len([]rune(m))
	m = strings.TrimPrefix(m, "+")
	if strings.HasPrefix(m, ".") || strings.HasPrefix(m, "-.") {
		m = strings.Replace(m, ".", "0.", 1)
	}
	return strings.TrimSuffix(m, ".")
}

func (l *lexer) ident() error {
	start := l.i
	for l.i < len(l.s) && isIdentRune(l.s[l.i]) {
		l.i++
	}
	word := string(l.s[start:l.i])
	l.skipSpace()
	switch {
	case l.peek() == ':':
		l.emit(jsonString(word)) // key
		return nil
	case word == "true" || word == "false" || word == "null":
		l.emit(word)
		return nil
	case word == "new":
		return nil // new Date(…)
	case l.peek() == '(':
		return l.helper(word)
	}
	return fmt.Errorf("unknown value: %s (quote it if it is text)", word)
}

// helper converts ObjectId("…") and friends.
func (l *lexer) helper(name string) error {
	l.i++ // (
	l.skipSpace()
	arg, quoted := "", false
	switch r := l.peek(); {
	case r == '"' || r == '\'':
		s, err := l.str()
		if err != nil {
			return err
		}
		arg, quoted = s, true
	case r == '-' || r >= '0' && r <= '9':
		arg = l.number()
	}
	l.skipSpace()
	if l.peek() != ')' {
		return fmt.Errorf("%s(…) is not closed", name)
	}
	l.i++
	switch name {
	case "ObjectId", "ObjectID":
		if _, err := bson.ObjectIDFromHex(arg); err != nil || !quoted {
			return fmt.Errorf(`ObjectId("…") must be 24 hex characters: %q`, arg)
		}
		l.emit(`{"$oid":` + jsonString(arg) + `}`)
	case "ISODate", "Date":
		t, err := parseDate(arg)
		if err != nil {
			return err
		}
		l.emit(`{"$date":{"$numberLong":"` + strconv.FormatInt(t.UnixMilli(), 10) + `"}}`)
	case "NumberLong", "Long":
		if _, err := strconv.ParseInt(arg, 10, 64); err != nil {
			return fmt.Errorf("NumberLong(…) must be an integer: %q", arg)
		}
		l.emit(`{"$numberLong":"` + arg + `"}`)
	case "NumberInt", "Int32":
		if _, err := strconv.ParseInt(arg, 10, 32); err != nil {
			return fmt.Errorf("NumberInt(…) must be an integer: %q", arg)
		}
		l.emit(`{"$numberInt":"` + arg + `"}`)
	case "NumberDecimal", "Decimal128":
		if _, err := bson.ParseDecimal128(arg); err != nil {
			return fmt.Errorf("NumberDecimal(…) must be a number: %q", arg)
		}
		l.emit(`{"$numberDecimal":"` + arg + `"}`)
	default:
		return fmt.Errorf("unknown function: %s()", name)
	}
	return nil
}

// parseDate accepts what people type into ISODate(); a date without a zone
// is UTC, as in mongosh.
func parseDate(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, strings.TrimSpace(s), time.UTC); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf(`cannot read date: %q (e.g. ISODate("2026-12-05") or "2026-12-05T14:30:00Z")`, s)
}

// ---------------------------------------------------------------- writing text

var plainKey = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// Key writes a field name the way a person would: bare when possible.
func Key(name string) string {
	if plainKey.MatchString(name) {
		return name
	}
	return jsonString(name)
}

// Value writes a BSON value as shell syntax; ok is false for types that
// have no simple literal (documents, arrays, binary, …).
func Value(v bson.RawValue) (string, bool) {
	switch v.Type {
	case bson.TypeString:
		return jsonString(v.StringValue()), true
	case bson.TypeObjectID:
		return `ObjectId("` + v.ObjectID().Hex() + `")`, true
	case bson.TypeBoolean:
		return strconv.FormatBool(v.Boolean()), true
	case bson.TypeInt32:
		return strconv.Itoa(int(v.Int32())), true
	case bson.TypeInt64:
		return strconv.FormatInt(v.Int64(), 10), true
	case bson.TypeDouble:
		return strconv.FormatFloat(v.Double(), 'g', -1, 64), true
	case bson.TypeDecimal128:
		return `NumberDecimal("` + v.Decimal128().String() + `")`, true
	case bson.TypeDateTime:
		return `ISODate("` + v.Time().UTC().Format("2006-01-02T15:04:05.000Z") + `")`, true
	case bson.TypeNull:
		return "null", true
	}
	return "", false
}

// AddCondition appends key: value to a typed query. If the key is already
// used at the top level, both are kept with $and.
func AddCondition(query, key, value string) string {
	cond := Key(key) + ": " + value
	q := strings.TrimSpace(query)
	d, err := Parse(q)
	switch {
	case err == nil && len(d) == 0:
		return "{" + cond + "}"
	case err == nil && !hasKey(d, key) && strings.HasPrefix(q, "{") && strings.HasSuffix(q, "}"):
		return strings.TrimSpace(strings.TrimSuffix(q, "}")) + ", " + cond + "}"
	case err == nil && !strings.HasPrefix(q, "{"):
		q = "{" + q + "}"
	}
	return "{$and: [" + q + ", {" + cond + "}]}"
}

func hasKey(d bson.D, k string) bool {
	for _, e := range d {
		if e.Key == k {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- sort

// SortKey is one entry of the sort document.
type SortKey struct {
	Field string
	Desc  bool
}

// ParseSort reads the sort document, e.g. {status: 1, total: -1}. Keys after
// _id are dropped: _id is unique, so they can never change the order.
func ParseSort(text string) ([]SortKey, error) {
	d, err := Parse(text)
	if err != nil {
		return nil, err
	}
	var keys []SortKey
	seen := map[string]bool{}
	for _, e := range d {
		if strings.HasPrefix(e.Key, "$") || e.Key == "" {
			return nil, fmt.Errorf("invalid sort field: %q", e.Key)
		}
		n, ok := direction(e.Value)
		if !ok {
			return nil, fmt.Errorf("%s: direction must be 1 (ascending) or -1 (descending)", e.Key)
		}
		if seen[e.Key] {
			return nil, fmt.Errorf("%s is listed twice", e.Key)
		}
		seen[e.Key] = true
		keys = append(keys, SortKey{Field: e.Key, Desc: n < 0})
		if e.Key == "_id" {
			break
		}
	}
	return keys, nil
}

// PagingKeys is the full key list used for keyset paging: the sort keys
// with _id appended as a tie breaker (default sort: _id ascending).
func PagingKeys(keys []SortKey) []SortKey {
	if len(keys) == 0 {
		return []SortKey{{Field: "_id"}}
	}
	if keys[len(keys)-1].Field == "_id" {
		return keys
	}
	return append(slices.Clone(keys), SortKey{Field: "_id", Desc: keys[len(keys)-1].Desc})
}

func direction(v any) (int, bool) {
	var f float64
	switch x := v.(type) {
	case int32:
		f = float64(x)
	case int64:
		f = float64(x)
	case float64:
		f = x
	default:
		return 0, false
	}
	switch f {
	case 1:
		return 1, true
	case -1:
		return -1, true
	}
	return 0, false
}

// FormatSort writes the sort back as text ("" for the default _id order).
func FormatSort(keys []SortKey) string {
	if len(keys) == 0 || len(keys) == 1 && keys[0].Field == "_id" && !keys[0].Desc {
		return ""
	}
	parts := make([]string, len(keys))
	for i, k := range keys {
		dir := "1"
		if k.Desc {
			dir = "-1"
		}
		parts[i] = Key(k.Field) + ": " + dir
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// ---------------------------------------------------------------- projection

type Projection struct {
	Doc     bson.D          // what is sent, as typed (nil = all fields)
	Include []string        // included paths in typed order (inclusion projection)
	Exclude map[string]bool // excluded paths (exclusion projection)
	HideID  bool            // {_id: 0}: the documents come without _id
}

// ParseProjection reads the projection. It is sent as typed: what the
// server returns is what is shown.
func ParseProjection(text string) (Projection, error) {
	d, err := Parse(text)
	if err != nil || len(d) == 0 {
		return Projection{}, err
	}
	p := Projection{Exclude: map[string]bool{}}
	for _, e := range d {
		if strings.HasPrefix(e.Key, "$") || e.Key == "" {
			return Projection{}, fmt.Errorf("invalid field: %q", e.Key)
		}
		n, isNum := direction01(e.Value)
		switch {
		case e.Key == "_id" && isNum && n == 0:
			p.HideID = true
		case isNum && n == 0:
			p.Exclude[e.Key] = true
		case e.Key != "_id":
			if _, isDoc := e.Value.(bson.D); !isDoc { // {$slice: …} and the like neither include nor exclude
				p.Include = append(p.Include, e.Key)
			}
		}
		p.Doc = append(p.Doc, e)
	}
	return p, nil
}

func direction01(v any) (float64, bool) {
	switch x := v.(type) {
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// ---------------------------------------------------------------- paging

// And combines two filters (either may be empty).
func And(a, b bson.D) bson.D {
	switch {
	case len(a) == 0:
		return b
	case len(b) == 0:
		return a
	}
	return bson.D{{Key: "$and", Value: bson.A{a, b}}}
}

// typeOrder is MongoDB's order of BSON types when sorting, with the
// $type alias of each; types with the same rank compare by value (all
// numbers, string and symbol). Array (rank 6) is left out: an _id is never
// one, and $type: "array" makes the server read the whole _id index.
var typeOrder = []struct {
	t     bson.Type
	alias string
	rank  int
}{
	{bson.TypeMinKey, "minKey", 0}, {bson.TypeUndefined, "undefined", 1}, {bson.TypeNull, "null", 2},
	{bson.TypeInt32, "int", 3}, {bson.TypeInt64, "long", 3}, {bson.TypeDouble, "double", 3}, {bson.TypeDecimal128, "decimal", 3},
	{bson.TypeString, "string", 4}, {bson.TypeSymbol, "symbol", 4},
	{bson.TypeEmbeddedDocument, "object", 5}, {bson.TypeBinary, "binData", 7},
	{bson.TypeObjectID, "objectId", 8}, {bson.TypeBoolean, "bool", 9}, {bson.TypeDateTime, "date", 10},
	{bson.TypeTimestamp, "timestamp", 11}, {bson.TypeRegex, "regex", 12}, {bson.TypeDBPointer, "dbPointer", 13},
	{bson.TypeJavaScript, "javascript", 14}, {bson.TypeCodeWithScope, "javascriptWithScope", 15}, {bson.TypeMaxKey, "maxKey", 16},
}

// AfterID builds the keyset condition for the page after an _id: larger
// _ids when up, smaller ones otherwise. $gt and $lt only compare values of
// the same type group, so the _ids of the types that sort after (or before)
// are added with $type. _id is never an array, which keeps this exact; a
// sort on any other field pages with skip instead.
func AfterID(id bson.RawValue, up bool) bson.D {
	op := "$gt"
	if !up {
		op = "$lt"
	}
	cmp := bson.D{{Key: "_id", Value: bson.D{{Key: op, Value: id}}}}
	r := -1
	for _, o := range typeOrder {
		if o.t == id.Type {
			r = o.rank
		}
	}
	var others bson.A
	for _, o := range typeOrder {
		if r >= 0 && (up && o.rank > r || !up && o.rank < r) {
			others = append(others, o.alias)
		}
	}
	if len(others) == 0 {
		return cmp
	}
	return bson.D{{Key: "$or", Value: bson.A{cmp, bson.D{{Key: "_id", Value: bson.D{{Key: "$type", Value: others}}}}}}}
}
