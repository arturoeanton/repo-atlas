package redact

import (
	"bytes"
	"encoding/json"
	"reflect"
)

// JSON hides secrets inside the string values (and keys) of a JSON
// document without breaking its syntax. Input that is not valid JSON is
// returned unchanged when it has nothing to hide, or replaced by its
// masked text otherwise.
func JSON(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if t := Block(string(b)); t != string(b) {
			return []byte(t)
		}
		return b
	}
	v, changed := jsonValue(v)
	if !changed {
		return b
	}
	out, err := json.Marshal(v)
	if err != nil {
		return b
	}
	return out
}

func jsonValue(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		t := Block(x)
		return t, t != x
	case []any:
		changed := false
		for i := range x {
			var c bool
			x[i], c = jsonValue(x[i])
			changed = changed || c
		}
		return x, changed
	case map[string]any:
		changed := false
		for k, e := range x {
			ne, c := jsonValue(e)
			nk := Text(k)
			if nk != k {
				delete(x, k)
				c = true
			}
			x[nk] = ne
			changed = changed || c
		}
		return x, changed
	}
	return v, false
}

// Strings hides secrets in every exported string reachable from ptr
// (structs, pointers, slices, arrays and maps), in place. It is used on
// report models before rendering, so the masking happens on raw text and
// never on escaped HTML.
func Strings(ptr any) {
	v := reflect.ValueOf(ptr)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return
	}
	walk(v.Elem(), 0)
}

func walk(v reflect.Value, depth int) {
	if depth > 64 || !v.IsValid() {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			if t := Block(v.String()); t != v.String() {
				v.SetString(t)
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			walk(v.Elem(), depth+1)
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		// The dynamic value is not addressable: copy, walk, store back.
		e := v.Elem()
		if v.CanSet() && (e.Kind() == reflect.String || e.Kind() == reflect.Struct || e.Kind() == reflect.Map || e.Kind() == reflect.Slice) {
			c := reflect.New(e.Type()).Elem()
			c.Set(e)
			walk(c, depth+1)
			v.Set(c)
		} else {
			walk(e, depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walk(v.Field(i), depth+1)
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			return // []byte: binary, not text
		}
		for i := 0; i < v.Len(); i++ {
			walk(v.Index(i), depth+1)
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		for _, k := range v.MapKeys() {
			e := v.MapIndex(k)
			c := reflect.New(e.Type()).Elem()
			c.Set(e)
			walk(c, depth+1)
			v.SetMapIndex(k, c)
		}
	}
}
