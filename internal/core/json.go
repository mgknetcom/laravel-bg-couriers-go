// Package core holds what every courier shares: the HTTP engine with the safe retry rule,
// error mapping, the list and token cache, and helpers for loosely typed JSON.
package core

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// M is a decoded JSON object.
type M = map[string]any

// Obj returns v as an object, or an empty one.
func Obj(v any) M {
	if m, ok := v.(M); ok {
		return m
	}

	return M{}
}

// Rows returns the objects of a JSON array, skipping everything else.
func Rows(v any) []M {
	list, _ := v.([]any)
	rows := make([]M, 0, len(list))
	for _, item := range list {
		if m, ok := item.(M); ok {
			rows = append(rows, m)
		}
	}

	return rows
}

// Str returns a scalar as trimmed text. Null, arrays and objects are "".
func Str(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "1"
		}
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	}

	return ""
}

// Float returns a number or a numeric string as a float.
func Float(v any) (float64, bool) {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()

		return f, err == nil
	case float64:
		return t, true
	case int:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)

		return f, err == nil
	}

	return 0, false
}

// FloatPtr is Float as a pointer, nil when v is not a number.
func FloatPtr(v any) *float64 {
	if f, ok := Float(v); ok {
		return &f
	}

	return nil
}

// Int returns a number as an int, or def.
func Int(v any, def int) int {
	if f, ok := Float(v); ok {
		return int(f)
	}

	return def
}

// Cents converts an amount to cents without float drift.
func Cents(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		return bg.CentsFromDecimal(t.String())
	case string:
		return bg.CentsFromDecimal(t)
	case float64:
		return bg.CentsFromFloat(t), true
	case int:
		return int64(t) * 100, true
	}

	return 0, false
}

// Raw encodes a value for the Raw fields.
func Raw(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil
	}

	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n"))
}

// Filled drops nil, empty strings and empty lists and maps. It keeps false and 0.
func Filled(values M) M {
	out := M{}
	for key, value := range values {
		if !Empty(value) {
			out[key] = value
		}
	}

	return out
}

// Empty reports whether a value is nil, "" or an empty list or map.
func Empty(value any) bool {
	if value == nil {
		return true
	}
	if s, ok := value.(string); ok {
		return s == ""
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map:
		return rv.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	}

	return false
}

// Merge copies src over dst recursively, like PHP's array_replace_recursive: objects are
// merged, everything else is replaced. It returns dst.
func Merge(dst, src M) M {
	for key, value := range src {
		if sub, ok := value.(M); ok {
			if existing, ok := dst[key].(M); ok {
				dst[key] = Merge(cloneMap(existing), sub)

				continue
			}
		}
		dst[key] = value
	}

	return dst
}

func cloneMap(m M) M {
	out := make(M, len(m))
	for k, v := range m {
		out[k] = v
	}

	return out
}

// Pluck picks one non-empty text field from every row, such as parcel ids.
func Pluck(rows any, key string) []string {
	var out []string
	for _, row := range Rows(rows) {
		if s := Str(row[key]); s != "" {
			out = append(out, s)
		}
	}

	return out
}

// Strings returns the non-empty texts of a JSON array.
func Strings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, item := range list {
		if s := Str(item); s != "" {
			out = append(out, s)
		}
	}

	return out
}

// Opt returns nil for an empty string, so Filled drops it.
func Opt(s string) any {
	if s == "" {
		return nil
	}

	return s
}

// OptInt returns nil for a value that is not a whole number, else the number.
func OptInt(s string) any {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}

	return nil
}

// Atoi returns s as a number, 0 when it is not one.
func Atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))

	return n
}

// Digits reports whether s is made of ASCII digits only.
func Digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// Or returns value, or fallback when value is empty.
func Or(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

// Positive returns n, or nil when it is not positive, so Filled drops it.
func Positive(n int) any {
	if n > 0 {
		return n
	}

	return nil
}

// PositiveFloat returns f, or nil when it is not positive, so Filled drops it.
func PositiveFloat(f float64) any {
	if f > 0 {
		return f
	}

	return nil
}

// False reports whether an environment value turns a default-on setting off.
func False(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "false", "0", "off", "no":
		return true
	}

	return false
}

// EachKey calls fn for every key of a JSON object in the order of the document, which a Go map
// does not keep. Anything that is not an object is ignored.
func EachKey(raw json.RawMessage, fn func(key string, value json.RawMessage)) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		key, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return
		}
		fn(key, value)
	}
}
