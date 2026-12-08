package bsonfmt

import (
	"encoding/base64"
	"fmt"
	"math"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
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
	var b strings.Builder
	if err := writeDoc(&b, doc, "", false); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeDoc(b *strings.Builder, doc bson.Raw, indent string, array bool) error {
	elems, err := doc.Elements()
	if err != nil {
		return err
	}
	open, closing := "{", "}"
	if array {
		open, closing = "[", "]"
	}
	if len(elems) == 0 {
		b.WriteString(open + closing)
		return nil
	}
	inner := indent + ShellIndent
	b.WriteString(open + "\n")
	for i, e := range elems {
		b.WriteString(inner)
		if !array {
			b.WriteString(shellString(e.Key()) + " : ")
		}
		if err := writeValue(b, e.Value(), inner); err != nil {
			return err
		}
		if i < len(elems)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(indent + closing)
	return nil
}

func writeValue(b *strings.Builder, v bson.RawValue, indent string) error {
	switch v.Type {
	case bson.TypeEmbeddedDocument:
		return writeDoc(b, v.Document(), indent, false)
	case bson.TypeArray:
		return writeDoc(b, bson.Raw(v.Array()), indent, true)
	}
	b.WriteString(ShellValue(v))
	return nil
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
