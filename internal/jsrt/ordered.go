package jsrt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// decodeOrdered reads one JSON value, objects as *Object in key order,
// numbers as float64.
func decodeOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &Object{Values: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("object key %v", kt)
				}
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				o.Set(k, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			a := []any{}
			for dec.More() {
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return a, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	case json.Number:
		return t.Float64()
	default:
		return t, nil
	}
}

// ToJSON encodes exported data as JSON text.
func ToJSON(v any) ([]byte, error) {
	if _, u := v.(Undefined); u {
		return nil, nil
	}
	return json.Marshal(v)
}

// Clone deep-copies exported data.
func Clone(v any) any {
	switch x := v.(type) {
	case *Object:
		c := &Object{Keys: append([]string(nil), x.Keys...), Values: make(map[string]any, len(x.Values))}
		for k, e := range x.Values {
			c.Values[k] = Clone(e)
		}
		return c
	case []any:
		c := make([]any, len(x))
		for i, e := range x {
			c[i] = Clone(e)
		}
		return c
	case map[string]any:
		c := make(map[string]any, len(x))
		for k, e := range x {
			c[k] = Clone(e)
		}
		return c
	default:
		return v
	}
}

// NewObject builds an *Object from alternating keys and values.
func NewObject(kv ...any) *Object {
	o := &Object{Values: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

// Field reads a key of exported data that is an object (*Object or
// map[string]any).
func Field(v any, k string) (any, bool) {
	switch x := v.(type) {
	case *Object:
		return x.Get(k)
	case map[string]any:
		e, ok := x[k]
		return e, ok
	}
	return nil, false
}

// StringField reads a string key ("" when absent or not a string).
func StringField(v any, k string) string {
	e, _ := Field(v, k)
	s, _ := e.(string)
	return s
}
