// Package bsonfmt formats BSON values for the table cells, the tree view and
// the JSON view.
package bsonfmt

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TypeName returns a short type name ("string", "objectId", "date", …).
func TypeName(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeDouble:
		return "double"
	case bson.TypeString:
		return "string"
	case bson.TypeEmbeddedDocument:
		return "object"
	case bson.TypeArray:
		return "array"
	case bson.TypeBinary:
		if st, _ := v.Binary(); st == 4 || st == 3 {
			return "uuid"
		}
		return "binary"
	case bson.TypeObjectID:
		return "objectId"
	case bson.TypeBoolean:
		return "bool"
	case bson.TypeDateTime:
		return "date"
	case bson.TypeNull:
		return "null"
	case bson.TypeRegex:
		return "regex"
	case bson.TypeInt32:
		return "int"
	case bson.TypeTimestamp:
		return "timestamp"
	case bson.TypeInt64:
		return "long"
	case bson.TypeDecimal128:
		return "decimal"
	case bson.TypeUndefined:
		return "undefined"
	case bson.TypeMinKey:
		return "minKey"
	case bson.TypeMaxKey:
		return "maxKey"
	case bson.TypeJavaScript, bson.TypeCodeWithScope:
		return "javascript"
	case bson.TypeSymbol:
		return "symbol"
	case bson.TypeDBPointer:
		return "dbPointer"
	}
	return v.Type.String()
}

// Cell is the short single-line form used in the table view.
func Cell(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeObjectID:
		return v.ObjectID().Hex()
	case bson.TypeDateTime:
		return v.Time().Local().Format("2006-01-02 15:04")
	case bson.TypeEmbeddedDocument:
		elems, _ := v.Document().Elements()
		return fmt.Sprintf("{…%d}", len(elems))
	case bson.TypeArray:
		vals, _ := v.Array().Values()
		return fmt.Sprintf("[%d]", len(vals))
	case bson.TypeBinary:
		st, data := v.Binary()
		if (st == 4 || st == 3) && len(data) == 16 {
			return uuid(data)
		}
		return fmt.Sprintf("Binary(%d bytes)", len(data))
	}
	return oneLine(Full(v))
}

// Full is the complete textual value (ObjectId as 24-char hex, dates in
// local time with milliseconds, strings raw).
func Full(v bson.RawValue) string {
	switch v.Type {
	case bson.TypeString:
		return v.StringValue()
	case bson.TypeObjectID:
		return v.ObjectID().Hex()
	case bson.TypeDateTime:
		return v.Time().Local().Format("2006-01-02 15:04:05.000 -07:00")
	case bson.TypeInt32:
		return strconv.Itoa(int(v.Int32()))
	case bson.TypeInt64:
		return strconv.FormatInt(v.Int64(), 10)
	case bson.TypeDouble:
		return strconv.FormatFloat(v.Double(), 'f', -1, 64)
	case bson.TypeDecimal128:
		return v.Decimal128().String()
	case bson.TypeBoolean:
		return strconv.FormatBool(v.Boolean())
	case bson.TypeNull:
		return "null"
	case bson.TypeUndefined:
		return "undefined"
	case bson.TypeRegex:
		p, o := v.Regex()
		return "/" + p + "/" + o
	case bson.TypeTimestamp:
		t, i := v.Timestamp()
		return fmt.Sprintf("Timestamp(%d, %d)", t, i)
	case bson.TypeBinary:
		st, data := v.Binary()
		if (st == 4 || st == 3) && len(data) == 16 {
			return uuid(data)
		}
		return fmt.Sprintf("Binary(subtype %d, %s)", st, hex.EncodeToString(data))
	case bson.TypeEmbeddedDocument, bson.TypeArray:
		s, err := ValueJSON(v)
		if err != nil {
			return v.String()
		}
		return s
	}
	return v.String()
}

func uuid(b []byte) string {
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func oneLine(s string) string {
	if !strings.ContainsAny(s, "\n\r\t\x1b") {
		return s
	}
	return strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\r", "⏎", "\t", " ", "\x1b", "␛").Replace(s)
}

// DocJSON renders a document as relaxed Extended JSON, indented.
func DocJSON(doc bson.Raw) (string, error) {
	b, err := bson.MarshalExtJSONIndent(doc, false, false, "", "  ")
	return string(b), err
}

// ValueJSON renders a single value as relaxed Extended JSON (wrapped in a
// throw-away document and unwrapped again).
func ValueJSON(v bson.RawValue) (string, error) {
	doc := bson.D{{Key: "v", Value: v}}
	b, err := bson.MarshalExtJSONIndent(doc, false, false, "", "  ")
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	s = strings.TrimPrefix(s, "{")
	s = strings.TrimSuffix(s, "}")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, `"v":`)
	return dedent(strings.TrimSpace(s)), nil
}

func dedent(s string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = strings.TrimPrefix(lines[i], "  ")
	}
	return strings.Join(lines, "\n")
}

// Lookup finds a dotted path in a document ("items.0.sku" also works for arrays).
func Lookup(doc bson.Raw, path string) (bson.RawValue, bool) {
	v, err := doc.LookupErr(strings.Split(path, ".")...)
	if err != nil {
		return bson.RawValue{}, false
	}
	return v, true
}
