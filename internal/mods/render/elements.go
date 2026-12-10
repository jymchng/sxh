// Package render is the daemon side of what mods draw: the element
// tables and the validation of a ui.render hook's tree, the per-site
// cache of drawings and its invalidation, the handlers a drawing holds
// (a press, a typed text and a pick come back as ui.press, ui.input and
// ui.select and run the mod's own closure), the session's standing UI
// record ($.ui.status rows, panes, placed rows, the bar, the theme), the
// calls a client answers (mods.client_call / mods.reply), the hot-reload
// question, and $.ui.mount for claude-code/testing.
//
// The protocol is docs/protocol/mods.md; the wire shapes are
// internal/protocol/dto (daemon) and pkg/client/mods.go (clients).
package render

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// Limits of one tree (Claude Code 2.1.339's: a Client post is bounded
// the same way, 2000 values, depth 32, 100 000 characters).
const (
	MaxDepth      = 32
	MaxElements   = 2000
	MaxChars      = 100000
	MaxRasterCols = 512
	MaxRasterRows = 256
	MaxRasterSum  = 262144
	MaxHref       = 2048
	MaxImageSide  = 255
)

// Surfaces a drawing is made for.
var Surfaces = []string{"terminal", "desktop", "mobile", "vscode"}

// tables are Elements[surface] of the types (d.ts `interface Elements`).
var tables = map[string][]string{
	"terminal": {"Box", "Text", "Button", "Input", "Select", "Link", "Code", "Markdown", "Progress", "Client", "Raster", "Image"},
	"desktop":  {"Box", "Text", "Button", "Input", "Select", "Svg", "Link", "Code", "Markdown", "Progress", "Client", "Shader", "Image"},
	"mobile":   {"Box", "Text", "Button", "Input", "Select", "Svg", "Link", "Code", "Markdown", "Progress", "Shader", "Image"},
	"vscode":   {"Box", "Text", "Button", "Input", "Select", "Svg", "Link", "Code", "Markdown", "Progress", "Image"},
}

// Elements lists a surface's element names (the terminal's when the
// surface is unknown).
func Elements(surface string) []string {
	if t, ok := tables[surface]; ok {
		return append([]string(nil), t...)
	}
	return append([]string(nil), tables["terminal"]...)
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// props are each element's props, from `<Element>Props` in the types.
var props = map[string]map[string]bool{
	"Box": set("key", "hover", "position", "top", "left", "right", "bottom", "anchor", "flexDirection", "flexGrow",
		"flexShrink", "flexWrap", "alignItems", "alignSelf", "justifyContent", "gap", "columnGap", "rowGap", "width",
		"height", "minWidth", "minHeight", "margin", "marginX", "marginY", "marginTop", "marginBottom", "marginLeft",
		"marginRight", "padding", "paddingX", "paddingY", "paddingTop", "paddingBottom", "paddingLeft", "paddingRight",
		"borderStyle", "borderColor", "borderDimColor", "backgroundColor", "overflow", "overflowX", "overflowY", "display",
		"mono", "blur"),
	"Text": set("key", "hover", "color", "backgroundColor", "dimColor", "size", "weight", "mono", "tabular", "bold", "italic",
		"underline", "strikethrough", "inverse", "dir", "wrap", "maxLines"),
	"Button":   set("key", "label", "hotkey", "action", "plain", "dimColor", "variant", "role", "autoFocus", "hover", "onPress"),
	"Input":    set("key", "label", "placeholder", "value", "submitLabel", "rows", "autoFocus", "onInput", "onSubmit"),
	"Select":   set("key", "label", "options", "value", "autoFocus", "onSelect"),
	"Link":     set("key", "href", "label"),
	"Code":     set("key", "source", "language", "path", "startLine", "format", "wrap"),
	"Markdown": set("key", "text", "dimColor", "onLinkPress", "pressableLinks"),
	"Progress": set("key", "label", "value", "max", "valueText", "color"),
	"Client":   set("key", "module", "props", "width", "height", "flexGrow", "autoFocus"),
	"Raster":   set("key", "columns", "rows", "cells"),
	"Image":    set("key", "source", "columns", "rows", "alt"),
	"Svg":      set("key", "source", "alt", "width", "height", "isInteractive"),
}

// handlerProps are the closures each element may hold, by prop.
var handlerProps = map[string][]string{
	"Button":   {"onPress"},
	"Input":    {"onInput", "onSubmit"},
	"Select":   {"onSelect"},
	"Markdown": {"onLinkPress"},
}

// required handlers: a pressable element without its closure is refused.
var requiredHandler = map[string]string{"Button": "onPress", "Input": "onSubmit", "Select": "onSelect"}

// siteOnly are the sites that draw a subset of the table.
var siteOnly = map[string]struct {
	names []string
	text  string
}{
	"StatusLine":   {[]string{"Box", "Text", "Link"}, "which draws only Box, Text and Link"},
	"CommandRow":   {[]string{"Box", "Text"}, "which draws only Box and Text, with no hover"},
	"Ask":          {[]string{"Box", "Text", "Link", "Code", "Markdown"}, "which draws only Box, Text, Link, Code and Markdown, with no hover or press"},
	"Underlay":     {[]string{"Box", "Text", "Raster", "Client"}, "which draws only Box, Text, Raster and Client"},
	"BesidePrompt": {[]string{"Box", "Text", "Client"}, "which draws only Box, Text and Client, with no hover"},
}

var borderStyles = set("single", "double", "round", "bold", "singleDouble", "doubleSingle", "classic", "arrow", "dashed", "quote")
var wraps = set("wrap", "truncate", "truncate-start", "truncate-middle", "truncate-end", "clip", "end", "middle")
var keyRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Handler is a closure a drawing holds: the element's key, its type,
// the plugin whose hook drew it, and its functions by prop.
type Handler struct {
	Type    string
	Key     string
	Plugin  string
	Funcs   map[string]*host.FuncRef
	Options []string // a Select's option values
}

// Drawing is a validated tree.
type Drawing struct {
	// Tree is the wire form: plain JSON data, handlers removed.
	Tree any
	// Handlers by "<plugin>\x00<key>".
	Handlers map[string]*Handler
	// Engine lists the engine node refs the tree places.
	Engine []int
}

// Release lets the drawing's closures go.
func (d *Drawing) Release() {
	if d == nil {
		return
	}
	for _, h := range d.Handlers {
		for _, f := range h.Funcs {
			f.Release()
		}
	}
}

// Problem is a tree the site refuses; its text is the reason in
// "returned the wrong shape (a tree <site> refuses: <text>)".
type Problem struct {
	Site string
	Text string
}

func (p *Problem) Error() string {
	return "a tree " + p.Site + " refuses: " + p.Text
}

type walker struct {
	surface, site, plugin string
	table, only           map[string]bool
	onlyText              string
	d                     *Drawing
	count                 int
	keys                  map[string]bool
	rasterCells           int
}

// Validate checks a tree a ui.render hook returned for a site of a
// surface and builds its wire form. plugin is whose instance it is (the
// plugin of a handler is the mod that holds the closure).
func Validate(surface, site, plugin string, tree host.Value) (*Drawing, error) {
	w := &walker{surface: surface, site: site, plugin: plugin, table: set(Elements(surface)...), keys: map[string]bool{},
		d: &Drawing{Handlers: map[string]*Handler{}}}
	if s, ok := siteOnly[site]; ok {
		w.only, w.onlyText = set(s.names...), s.text
	}
	// On a refusal the closures are kept: a tree that fails after next(e)
	// resolved leaves next's tree standing, closures and all.
	out, err := w.node(tree, 0, true)
	if err != nil {
		return nil, &Problem{Site: site, Text: err.Error()}
	}
	if f, ok := out.(fragment); ok {
		// A withheld element at the root: its children in a plain Box.
		root := map[string]any{"type": "Box", "props": map[string]any{}}
		if len(f) > 0 {
			root["children"] = []any(f)
		}
		out = root
	}
	w.d.Tree = out
	b, _ := json.Marshal(out)
	if len(b) > MaxChars {
		return nil, &Problem{Site: site, Text: fmt.Sprintf("a tree serializing to more than %d characters", MaxChars)}
	}
	return w.d, nil
}

func errf(format string, a ...any) error { return fmt.Errorf(format, a...) }

func (w *walker) node(v host.Value, depth int, root bool) (any, error) {
	if depth > MaxDepth {
		return nil, errf("a tree nests deeper than %d", MaxDepth)
	}
	switch x := v.(type) {
	case string:
		if root {
			return nil, errf("the root must be an element")
		}
		return checkText(x)
	case float64:
		if root {
			return nil, errf("the root must be an element")
		}
		return jsNumber(x), nil
	case *jsrt.Object:
		return w.element(x, depth)
	case map[string]any:
		return w.element(objectOf(x), depth)
	case nil, jsrt.Undefined:
		if root {
			return nil, errf("the root must be an element")
		}
		return nil, errf("a child that is null or undefined is not an element")
	default:
		return nil, errf("something that is not a tree element (%T)", v)
	}
}

func objectOf(m map[string]any) *jsrt.Object {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	o := jsrt.NewObject()
	for _, k := range keys {
		o.Set(k, m[k])
	}
	return o
}

func jsNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprint(f)
}

func checkText(s string) (string, error) {
	for _, r := range s {
		if r == 0x1b || (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return "", errf("a text child holds a control character (an escape sequence)")
		}
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return s, nil
}

func (w *walker) element(o *jsrt.Object, depth int) (any, error) {
	w.count++
	if w.count > MaxElements {
		return nil, errf("a tree of more than %d elements", MaxElements)
	}
	tv, _ := o.Get("type")
	tag, ok := tv.(string)
	if !ok {
		return nil, errf("something that is not a tree element")
	}
	if tag == "engine" {
		rv, ok := o.Get("ref")
		f, isNum := rv.(float64)
		if !ok || !isNum {
			return nil, errf("engine node without a ref is not an element")
		}
		for _, k := range o.Keys {
			if k != "type" && k != "ref" {
				return nil, errf("engine node takes only type and ref, not a tree of its own: hide or reorder in what next(e) gets, and answer what it answers")
			}
		}
		w.d.Engine = append(w.d.Engine, int(f))
		return map[string]any{"type": "engine", "ref": int(f)}, nil
	}
	if isFragment(tag) {
		return w.fragment(o, depth)
	}
	if !w.table[tag] {
		if _, known := props[tag]; known || tag == "Shader" {
			return nil, errf("%s, which the %s does not draw", tag, w.surface)
		}
		return nil, errf("unknown element type %q (the elements are %s)", tag, strings.Join(Elements(w.surface), ", "))
	}
	if w.only != nil && !w.only[tag] {
		return nil, errf("%s in a %s, %s: take it out", tag, w.site, w.onlyText)
	}
	pv, _ := o.Get("props")
	var p *jsrt.Object
	switch x := pv.(type) {
	case nil, jsrt.Undefined:
		p = jsrt.NewObject()
	case *jsrt.Object:
		p = x
	case map[string]any:
		p = objectOf(x)
	default:
		return nil, errf("%s props that are not an object", tag)
	}
	out := map[string]any{"type": tag}
	wireProps := map[string]any{}
	funcs := map[string]*host.FuncRef{}
	allowed := props[tag]
	// name is how Claude Code's checks name the element: Button "<key>".
	name := tag
	if kv, ok := p.Get("key"); ok {
		if ks, ok := kv.(string); ok && ks != "" {
			name = fmt.Sprintf("%s %q", tag, ks)
		}
	} else if lv, ok := p.Get("label"); ok {
		if ls, ok := lv.(string); ok && ls != "" {
			name = fmt.Sprintf("%s %q", tag, ls)
		}
	}
	for _, k := range p.Keys {
		v := p.Values[k]
		if k == "children" {
			continue
		}
		if _, u := v.(jsrt.Undefined); u {
			continue
		}
		if allowed != nil && !allowed[k] {
			return nil, errf("%s prop %q is not allowed", tag, k)
		}
		if f, isFn := v.(*host.FuncRef); isFn {
			if !isHandlerProp(tag, k) {
				return nil, errf("a drawing with a function where plain data goes; a closure rides only in an element's onPress or onEvent")
			}
			funcs[k] = f
			continue
		}
		if isHandlerProp(tag, k) {
			return nil, errf("%s prop %q is not a function", tag, k)
		}
		if w.only != nil && k == "hover" && (w.site == "CommandRow" || w.site == "Ask" || w.site == "BesidePrompt") {
			return nil, errf("hover in a %s, %s: take it out", w.site, w.onlyText)
		}
		if err := checkProp(tag, name, k, v); err != nil {
			return nil, err
		}
		wireProps[k] = plain(v)
	}
	// Children: the props' children (a constructor's) or the element's.
	var kids []any
	cv, hasKids := o.Get("children")
	if !hasKids {
		cv, hasKids = p.Get("children")
	}
	if hasKids {
		if _, u := cv.(jsrt.Undefined); !u && cv != nil {
			list, ok := cv.([]any)
			if !ok {
				if s, isStr := cv.(string); isStr {
					list = []any{s}
				} else {
					return nil, errf("children that are not an array")
				}
			}
			for _, c := range list {
				if c == nil || c == false || c == true {
					continue
				}
				if _, u := c.(jsrt.Undefined); u {
					continue
				}
				if tag != "Box" && tag != "Text" && tag != "Button" {
					return nil, errf("%s takes no children", tag)
				}
				x, err := w.node(c, depth+1, false)
				if err != nil {
					return nil, err
				}
				if f, ok := x.(fragment); ok {
					kids = append(kids, f...)
					continue
				}
				kids = append(kids, x)
			}
		}
	}
	if err := w.checkElement(tag, wireProps, kids); err != nil {
		return nil, err
	}
	if len(wireProps) > 0 || tag != "" {
		out["props"] = wireProps
	}
	if len(kids) > 0 {
		out["children"] = kids
	}
	// Closures and keys.
	key, _ := wireProps["key"].(string)
	if tag == "Button" && key == "" {
		if l, ok := wireProps["label"].(string); ok && l != "" {
			key = l
		} else if len(kids) == 1 {
			if s, ok := kids[0].(string); ok {
				key = s
			}
		}
	}
	if need, ok := requiredHandler[tag]; ok && funcs[need] == nil {
		if !(tag == "Input" && funcs["onInput"] != nil) {
			return nil, errf("%s", missingHandler[tag])
		}
	}
	interactive := len(funcs) > 0 || tag == "Client" || tag == "Raster" || tag == "Image"
	if (tag == "Input" || tag == "Select" || tag == "Raster" || tag == "Client" || (tag == "Markdown" && funcs["onLinkPress"] != nil)) && key == "" {
		return nil, errf("%s needs a key", tag)
	}
	if interactive {
		owner := w.plugin
		for _, f := range funcs {
			if p := f.Plugin(); p != "" {
				owner = p
			}
			break
		}
		if owner != "" {
			out["plugin"] = owner
		}
		if key != "" {
			id := owner + "\x00" + key
			if w.keys[id] {
				return nil, errf("%s %q is drawn twice; each takes its own key", tag, key)
			}
			w.keys[id] = true
			if len(funcs) > 0 {
				h := &Handler{Type: tag, Key: key, Plugin: owner, Funcs: funcs}
				if tag == "Select" {
					for _, opt := range asList(wireProps["options"]) {
						if s := jsrt.StringField(opt, "value"); s != "" {
							h.Options = append(h.Options, s)
						}
					}
				}
				w.d.Handlers[id] = h
			}
		}
	}
	return out, nil
}

func isHandlerProp(tag, k string) bool {
	for _, h := range handlerProps[tag] {
		if h == k {
			return true
		}
	}
	return false
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// plain converts exported data to JSON-ready values.
func plain(v any) any {
	switch x := v.(type) {
	case *jsrt.Object:
		m := make(map[string]any, len(x.Keys))
		for _, k := range x.Keys {
			if _, u := x.Values[k].(jsrt.Undefined); u {
				continue
			}
			m[k] = plain(x.Values[k])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	case jsrt.Undefined:
		return nil
	case *jsrt.RegExp:
		return map[string]any{}
	default:
		return v
	}
}

func num(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

func whole(v any, lo, hi float64) bool {
	f, ok := num(v)
	return ok && f == math.Trunc(f) && f >= lo && f <= hi
}

func checkProp(tag, name, k string, v any) error {
	str := func() (string, error) {
		s, ok := v.(string)
		if !ok {
			return "", errf("%s prop %q must be a string", tag, k)
		}
		return s, nil
	}
	trueOnly := func() error {
		if v != true {
			return errf("%s %s is true or absent", name, k)
		}
		return nil
	}
	switch tag + "." + k {
	case "Box.borderStyle":
		// Unknown names draw no border (docs §6.7); a string is all it takes.
		if _, err := str(); err != nil {
			if _, isObj := v.(*jsrt.Object); !isObj {
				return err
			}
		}
	case "Text.wrap":
		s, err := str()
		if err != nil {
			return err
		}
		if !wraps[s] {
			return errf("Text wrap %q is not one of wrap, truncate, truncate-start, truncate-middle, truncate-end, clip", s)
		}
	case "Text.maxLines", "Input.rows":
		if !whole(v, 1, 1000) {
			return errf("%s %s must be a whole number from 1", tag, k)
		}
	case "Button.label", "Input.label", "Select.label", "Input.placeholder", "Input.value", "Input.submitLabel",
		"Select.value", "Code.source", "Code.language", "Code.path", "Markdown.text", "Client.module", "Button.action",
		"Image.alt", "Raster.cells":
		s, err := str()
		if err != nil {
			return err
		}
		if (k == "label" || k == "placeholder" || k == "submitLabel") && strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return errf("%s label holds a control character", name)
		}
	case "Button.hotkey":
		s, err := str()
		if err != nil {
			return err
		}
		// One digit, one lowercase letter, or (2.1.333+, M6) punctuation.
		if utf8.RuneCountInString(s) != 1 {
			return errf("%s hotkey must be one digit 0-9, one lowercase letter a-z or one ASCII punctuation mark (/ ? . [ -)", name)
		}
		r, _ := utf8.DecodeRuneInString(s)
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", r)) {
			return errf("%s hotkey must be one digit 0-9, one lowercase letter a-z or one ASCII punctuation mark (/ ? . [ -)", name)
		}
	case "Button.plain":
		if v != true {
			return errf("%s plain is true or absent", name)
		}
	case "Button.role":
		if v != "dismiss" {
			return errf("%s role is \"dismiss\" or absent", name)
		}
	case "Button.autoFocus", "Input.autoFocus", "Select.autoFocus", "Client.autoFocus":
		return trueOnly()
	case "Button.variant":
		if _, err := str(); err != nil {
			return err
		}
	case "Select.options":
		l, ok := v.([]any)
		if !ok || len(l) == 0 {
			return errf("options are { value: string, label?: string }")
		}
		seen := map[string]bool{}
		for _, o := range l {
			val, _ := jsrt.Field(o, "value")
			s, ok := val.(string)
			if !ok {
				return errf("options are { value: string, label?: string }")
			}
			if seen[s] {
				return errf("Select option %q is listed twice; values are unique", s)
			}
			seen[s] = true
		}
	case "Link.href":
		s, err := str()
		if err != nil {
			return err
		}
		if len(s) > MaxHref {
			return errf("Link href longer than %d characters as written", MaxHref)
		}
	case "Link.label":
		s, err := str()
		if err != nil {
			return errf("Link label must be a string")
		}
		if strings.TrimSpace(s) == "" {
			return errf("Link label is blank (leave it out to draw the URL)")
		}
	case "Code.format":
		if v != "diff" && v != "source" {
			return errf("Code format is \"source\" or \"diff\"")
		}
	case "Code.startLine":
		if !whole(v, 1, math.MaxInt32) {
			return errf("Code startLine must be a positive integer")
		}
	case "Progress.value", "Progress.max":
		if _, ok := num(v); !ok {
			return errf("Progress value and max must be numbers")
		}
	case "Raster.columns":
		if !whole(v, 1, MaxRasterCols) {
			return errf("Raster columns must be a whole number from 1 to %d", MaxRasterCols)
		}
	case "Raster.rows":
		if !whole(v, 1, MaxRasterRows) {
			return errf("Raster rows must be a whole number from 1 to %d", MaxRasterRows)
		}
	case "Image.columns", "Image.rows":
		if !whole(v, 1, MaxImageSide) {
			return errf("Image %s must be a whole number from 1 to %d", k, MaxImageSide)
		}
	}
	return nil
}

func (w *walker) checkElement(tag string, p map[string]any, kids []any) error {
	switch tag {
	case "Link":
		if _, ok := p["href"]; !ok {
			return errf("Link props must be { href }")
		}
	case "Code":
		if _, ok := p["source"]; !ok {
			return errf("Code props must be { source }")
		}
	case "Markdown":
		if _, ok := p["text"]; !ok {
			return errf("Markdown props must be { text }, a string, key a string, dimColor a boolean and pressableLinks a list of hrefs")
		}
	case "Select":
		if _, ok := p["options"]; !ok {
			return errf("Select props must be { key, options } and any of label, value, autoFocus")
		}
	case "Progress":
		if _, ok := p["label"]; !ok {
			return errf("Progress label must be a non-blank string")
		}
	case "Client":
		if _, ok := p["module"]; !ok {
			return errf("Client props must be { key, module }, both non-empty strings, and any of props, width, height, flexGrow, autoFocus")
		}
	case "Raster":
		c, _ := num(p["columns"])
		r, _ := num(p["rows"])
		if c == 0 || r == 0 {
			return errf("Raster props must be { key, columns, rows, cells }, key a non-empty string, and nothing else (no hover or onPress yet)")
		}
		w.rasterCells += int(c * r)
		if w.rasterCells > MaxRasterSum {
			return errf("more than %d Raster cells in one tree", MaxRasterSum)
		}
	case "Image":
		if _, ok := p["source"]; !ok {
			return errf("Image props must be { source, columns, rows, alt }")
		}
		if _, ok := p["alt"]; !ok {
			return errf("Image alt must be a string")
		}
	case "Button":
		if _, ok := p["label"]; !ok && len(kids) == 0 {
			return errf("a card Button with no name: give it a label or a text")
		}
	}
	return nil
}

// ValidKey reports whether s is 1 to 64 of letters, digits, `_` and `-`
// (pane ids, toast keys).
func ValidKey(s string) bool { return keyRE.MatchString(s) }

// missingHandler is Claude Code's refusal of a hook's element drawn
// without its closure.
var missingHandler = map[string]string{
	"Button":   "a Button without an onPress function; a render hook draws one with <Button key label onPress>",
	"Input":    "an Input without an onSubmit function; a render hook draws one with <Input key onSubmit>",
	"Select":   "a Select without an onSelect function; a render hook draws one with <Select key options onSelect>",
	"Markdown": "a pressable Markdown without an onLinkPress function; a render hook draws one with <Markdown key text onLinkPress>",
}

// fragment is a withheld element's children, drawn in its place.
type fragment []any

func (w *walker) fragment(o *jsrt.Object, depth int) (any, error) {
	cv, _ := o.Get("children")
	var out fragment
	for _, c := range asList(cv) {
		if c == nil || c == false || c == true {
			continue
		}
		if _, u := c.(jsrt.Undefined); u {
			continue
		}
		x, err := w.node(c, depth+1, false)
		if err != nil {
			return nil, err
		}
		if f, ok := x.(fragment); ok {
			out = append(out, f...)
			continue
		}
		out = append(out, x)
	}
	return out, nil
}
