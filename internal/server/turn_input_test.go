package server

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestTurnInputForms(t *testing.T) {
	for _, c := range []struct {
		in     string
		text   string
		blocks []string
		bad    bool
	}{
		{in: `"hi"`, text: "hi"},
		{in: `["a","b"]`, blocks: []string{"a", "b"}},
		{in: `[{"type":"text","text":"a"},"b"]`, blocks: []string{"a", "b"}},
		{in: `["only"]`, text: "only"},
		{in: `[{"type":"image","text":"x"}]`, bad: true},
		{in: `42`, bad: true},
	} {
		var ti turnInput
		err := json.Unmarshal([]byte(c.in), &ti)
		if (err != nil) != c.bad {
			t.Fatalf("%s: err %v", c.in, err)
		}
		if !c.bad && (ti.text != c.text || !reflect.DeepEqual(ti.blocks, c.blocks)) {
			t.Fatalf("%s: got %q %q", c.in, ti.text, ti.blocks)
		}
	}
}
