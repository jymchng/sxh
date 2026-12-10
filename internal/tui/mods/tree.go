// Package mods draws what Claude Code mods render on the terminal (mods
// area 5, docs/mods/sxh-plan.md §5): the element tree renderer for the
// twelve terminal elements, toasts, status entries, the band above the
// prompt, panes (docked and inline), focus and key routing inside them,
// and the host of `Client` surface modules.
//
// Hooks run in sxh-daemon (internal/mods, area 1); the daemon answers
// mods.render with plain-data trees ({type, props, children}) that this
// package lays out into styled terminal rows. Handlers stay in the mod:
// a press, an input or a pick goes back as a mods.ui_event. Nothing here
// imports a daemon package (pkg/client TestClientsDoNotLinkDaemonInternals);
// internal/jsrt runs Client modules.
//
// What each surface looks like is taken line for line from Claude Code
// 2.1.339 (docs/mods/live-captures.md and captures/).
package mods

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Node is one element of a mod's drawing: an element (Type "Box", "Text",
// ...), a run of text (Type TextNode), or Claude Code's own drawing of a
// site (Type EngineNode, Ref naming it).
type Node struct {
	Type     string
	Props    map[string]any
	Children []*Node
	// Text is the string of a TextNode.
	Text string
	// Ref names the engine's drawing an EngineNode stands for.
	Ref string
	// Plugin is whose hook drew the element (the daemon marks the
	// elements a person acts on): a press goes back to it.
	Plugin string
}

// Node types that are not elements.
const (
	TextNode   = "#text"
	EngineNode = "engine"
)

// Decode reads a tree as the daemon sends it: an element object
// {type, props, children}, a string or a number (text), an array (a
// fragment) or null/false/true (nothing). Children may also come as
// props.children. A nil node with no error means "nothing drawn".
func Decode(raw json.RawMessage) (*Node, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return FromValue(v)
}

// FromValue builds a tree from decoded JSON (map[string]any, []any,
// strings, float64, bool, nil).
func FromValue(v any) (*Node, error) {
	return fromValue(v, 0)
}

const maxDepth = 64

func fromValue(v any, depth int) (*Node, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("the tree is deeper than %d", maxDepth)
	}
	switch x := v.(type) {
	case nil, bool:
		return nil, nil
	case string:
		return &Node{Type: TextNode, Text: x}, nil
	case float64:
		return &Node{Type: TextNode, Text: numText(x)}, nil
	case json.Number:
		return &Node{Type: TextNode, Text: x.String()}, nil
	case []any:
		f := &Node{Type: "Fragment"}
		for _, c := range x {
			n, err := fromValue(c, depth+1)
			if err != nil {
				return nil, err
			}
			if n != nil {
				f.Children = append(f.Children, n)
			}
		}
		return f, nil
	case map[string]any:
		typ, _ := x["type"].(string)
		if typ == "" {
			return nil, fmt.Errorf("an element has no type")
		}
		n := &Node{Type: typ}
		n.Plugin, _ = x["plugin"].(string)
		if typ == EngineNode {
			switch r := x["ref"].(type) {
			case string:
				n.Ref = r
			case nil:
			default:
				b, _ := json.Marshal(r)
				n.Ref = string(b)
			}
			return n, nil
		}
		props, _ := x["props"].(map[string]any)
		if props == nil {
			props = map[string]any{}
		}
		kids, hasKids := x["children"]
		if !hasKids {
			kids, hasKids = props["children"]
		}
		delete(props, "children")
		n.Props = props
		if hasKids {
			c, err := fromValue(kids, depth+1)
			if err != nil {
				return nil, err
			}
			if c != nil {
				if c.Type == "Fragment" {
					n.Children = c.Children
				} else {
					n.Children = []*Node{c}
				}
			}
		}
		return n, nil
	}
	return nil, fmt.Errorf("an element is a %T", v)
}

func numText(f float64) string {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		if math.IsNaN(f) {
			return "NaN"
		}
		if f > 0 {
			return "Infinity"
		}
		return "-Infinity"
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// flatten returns the children with fragments opened in place.
func (n *Node) flatten() []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c == nil {
			continue
		}
		if c.Type == "Fragment" {
			out = append(out, c.flatten()...)
			continue
		}
		out = append(out, c)
	}
	return out
}

// Str returns a string prop ("" when absent or not a string).
func (n *Node) Str(k string) string {
	if n == nil || n.Props == nil {
		return ""
	}
	switch v := n.Props[k].(type) {
	case string:
		return v
	case float64:
		return numText(v)
	}
	return ""
}

// Bool reports a true prop.
func (n *Node) Bool(k string) bool {
	if n == nil || n.Props == nil {
		return false
	}
	b, _ := n.Props[k].(bool)
	return b
}

// Has reports a prop that is present and not null or false (handlers
// arrive as a marker: the daemon keeps them in the mod).
func (n *Node) Has(k string) bool {
	if n == nil || n.Props == nil {
		return false
	}
	v, ok := n.Props[k]
	if !ok || v == nil {
		return false
	}
	if b, isB := v.(bool); isB {
		return b
	}
	return true
}

// Num returns a numeric prop and whether it is a number.
func (n *Node) Num(k string) (float64, bool) {
	if n == nil || n.Props == nil {
		return 0, false
	}
	switch v := n.Props[k].(type) {
	case float64:
		return v, true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

// Key is the element's key: props.key, else a Button's label or single
// string child (Claude Code's default).
func (n *Node) Key() string {
	if k := n.Str("key"); k != "" {
		return k
	}
	if n.Type == "Button" {
		if l := n.Str("label"); l != "" {
			return l
		}
		if t := n.plainText(); t != "" {
			return t
		}
	}
	return ""
}

// plainText is the text of a node's string children, joined.
func (n *Node) plainText() string {
	var b strings.Builder
	var walk func(*Node)
	walk = func(c *Node) {
		if c == nil {
			return
		}
		if c.Type == TextNode {
			b.WriteString(c.Text)
			return
		}
		for _, k := range c.Children {
			walk(k)
		}
	}
	for _, c := range n.Children {
		walk(c)
	}
	return b.String()
}

// Walk visits every node depth first.
func (n *Node) Walk(fn func(*Node)) {
	if n == nil {
		return
	}
	fn(n)
	for _, c := range n.Children {
		c.Walk(fn)
	}
}
