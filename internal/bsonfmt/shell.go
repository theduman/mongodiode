package bsonfmt

import (
	"encoding/base64"
	"fmt"
	"math"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/filter"
)

// ShellIndent is one indentation level of the shell format.
const ShellIndent = "    "

// DocShell renders a document in the mongo shell / Studio 3T style:
//
//	{
//	    "_id" : ObjectId("69563791164650dc7e756d0c"),
//	    "createdAt" : ISODate("2026-01-01T09:01:00.000+0000"),
//	    "total" : 37.5
//	}
func DocShell(doc bson.Raw) (string, error) {
	s, _, err := docShell(doc, false, 0)
	return s, err
}

// DocShellCut is DocShell with strings longer than maxValue characters and
// binary data longer than maxValue bytes cut, each with a note of its full
// size in bytes: /* 150000 bytes, cut */.
func DocShellCut(doc bson.Raw, maxValue int) (string, error) {
	s, _, err := docShell(doc, false, maxValue)
	return s, err
}

// LineRef is the field a line of DocShellRefs shows: its dotted path (array
// elements by index, e.g. "items.0.sku") and value. Lines without a field
// (the outer braces, closing brackets) have an empty Path.
type LineRef struct {
	Path  string
	Value bson.RawValue
}

// DocShellRefs is DocShell plus, for each output line, the field on it.
func DocShellRefs(doc bson.Raw) (string, []LineRef, error) {
	return docShell(doc, true, 0)
}

func docShell(doc bson.Raw, withRefs bool, maxValue int) (string, []LineRef, error) {
	w := shellWriter{maxValue: maxValue}
	if withRefs {
		w.refs = []LineRef{{}}
	}
	if err := w.doc(doc, "", "", false); err != nil {
		return "", nil, err
	}
	return w.b.String(), w.refs, nil
}

type shellWriter struct {
	b        strings.Builder
	refs     []LineRef // one per line written so far; nil = not collected
	maxValue int       // > 0: cut longer strings and binary data (DocShellCut)
}

func (w *shellWriter) newline() {
	w.b.WriteByte('\n')
	if w.refs != nil {
		w.refs = append(w.refs, LineRef{})
	}
}

func (w *shellWriter) doc(doc bson.Raw, indent, prefix string, array bool) error {
	elems, err := doc.Elements()
	if err != nil {
		return err
	}
	open, closing := "{", "}"
	if array {
		open, closing = "[", "]"
	}
	if len(elems) == 0 {
		w.b.WriteString(open + closing)
		return nil
	}
	inner := indent + ShellIndent
	w.b.WriteString(open)
	w.newline()
	for i, e := range elems {
		key := e.Key()
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if w.refs != nil {
			w.refs[len(w.refs)-1] = LineRef{Path: path, Value: e.Value()}
		}
		w.b.WriteString(inner)
		if !array {
			w.b.WriteString(shellString(key) + " : ")
		}
		if err := w.value(e.Value(), inner, path); err != nil {
			return err
		}
		if i < len(elems)-1 {
			w.b.WriteByte(',')
		}
		w.newline()
	}
	w.b.WriteString(indent + closing)
	return nil
}

func (w *shellWriter) value(v bson.RawValue, indent, path string) error {
	switch v.Type {
	case bson.TypeEmbeddedDocument:
		return w.doc(v.Document(), indent, path, false)
	case bson.TypeArray:
		return w.doc(bson.Raw(v.Array()), indent, path, true)
	}
	w.b.WriteString(cutValue(v, w.maxValue))
	return nil
}

// cutValue is ShellValue, with a string longer than max characters or
// binary data longer than max bytes cut (max > 0).
func cutValue(v bson.RawValue, max int) string {
	if max <= 0 {
		return ShellValue(v)
	}
	switch v.Type {
	case bson.TypeString:
		s, n := v.StringValue(), 0
		for i := range s {
			if n == max {
				return shellString(s[:i]+"…") + fmt.Sprintf(" /* %d bytes, cut */", len(s))
			}
			n++
		}
	case bson.TypeBinary:
		if st, data := v.Binary(); len(data) > max {
			return fmt.Sprintf(`BinData(%d, "%s…") /* %d bytes, cut */`, st, base64.StdEncoding.EncodeToString(data[:max]), len(data))
		}
	}
	return ShellValue(v)
}

// InlineShell renders a value in shell syntax on one line.
func InlineShell(v bson.RawValue) string {
	var parts []string
	switch v.Type {
	case bson.TypeEmbeddedDocument:
		elems, _ := v.Document().Elements()
		for _, e := range elems {
			parts = append(parts, filter.Key(e.Key())+": "+InlineShell(e.Value()))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case bson.TypeArray:
		vals, _ := v.Array().Values()
		for _, e := range vals {
			parts = append(parts, InlineShell(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return ShellValue(v)
}

// ShellValue renders a scalar value in shell syntax.
func ShellValue(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeString:
		return shellString(v.StringValue())
	case bson.TypeObjectID:
		return `ObjectId("` + v.ObjectID().Hex() + `")`
	case bson.TypeDateTime:
		return `ISODate("` + v.Time().UTC().Format("2006-01-02T15:04:05.000-0700") + `")`
	case bson.TypeInt32:
		return strconv.Itoa(int(v.Int32()))
	case bson.TypeInt64:
		return "NumberLong(" + strconv.FormatInt(v.Int64(), 10) + ")"
	case bson.TypeDouble:
		return shellDouble(v.Double())
	case bson.TypeDecimal128:
		return `NumberDecimal("` + v.Decimal128().String() + `")`
	case bson.TypeBoolean:
		return strconv.FormatBool(v.Boolean())
	case bson.TypeNull:
		return "null"
	case bson.TypeUndefined:
		return "undefined"
	case bson.TypeMinKey:
		return "MinKey()"
	case bson.TypeMaxKey:
		return "MaxKey()"
	case bson.TypeRegex:
		pat, opts := v.Regex()
		return "/" + pat + "/" + opts
	case bson.TypeTimestamp:
		t, i := v.Timestamp()
		return fmt.Sprintf("Timestamp(%d, %d)", t, i)
	case bson.TypeBinary:
		st, data := v.Binary()
		if st == 4 && len(data) == 16 {
			return `UUID("` + uuid(data) + `")`
		}
		return fmt.Sprintf(`BinData(%d, "%s")`, st, base64.StdEncoding.EncodeToString(data))
	case bson.TypeJavaScript:
		return "Code(" + shellString(v.JavaScript()) + ")"
	case bson.TypeSymbol:
		return shellString(v.Symbol())
	}
	return oneLine(Full(v)) // rare legacy types
}

func shellDouble(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	var s string
	if a := math.Abs(f); a == 0 || (a >= 1e-6 && a < 1e21) {
		s = strconv.FormatFloat(f, 'f', -1, 64)
	} else {
		s = strconv.FormatFloat(f, 'g', -1, 64)
	}
	if !strings.ContainsAny(s, ".e") {
		s += ".0" // keep doubles apart from integers, as the shell does
	}
	return s
}

// shellString quotes s as a JSON string (non-ASCII text stays readable).
func shellString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
