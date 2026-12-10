package jsrt

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/base64"
	"fmt"
	"hash"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/dop251/goja"
)

//go:embed globals.js
var globalsJS string

// GlobalOptions choose the web globals Install adds.
type GlobalOptions struct {
	// Console adds a console whose methods write to Log (a surface
	// module's environment has one; a hooks module's has none).
	Console bool
	Log     func(level, text string)
	// NoCodeGen makes eval and the Function constructors over a string
	// throw, as a mod's environment does.
	NoCodeGen bool
}

// Install adds the web globals of a sandboxed module to vm:
// AbortController, AbortSignal, TextEncoder, TextDecoder, URL,
// URLSearchParams, crypto (getRandomValues, randomUUID, subtle.digest),
// structuredClone, queueMicrotask, atob, btoa, Uint8Array.fromBase64 and
// toBase64. No timers: a host gives its own.
func Install(vm *goja.Runtime, opts GlobalOptions) error {
	host := vm.NewObject()
	_ = host.Set("encode", func(s string) goja.Value {
		b := []byte(s)
		return vm.ToValue(vm.NewArrayBuffer(b))
	})
	_ = host.Set("decode", func(call goja.FunctionCall) goja.Value {
		b := bytesOf(vm, call.Argument(0))
		fatal := call.Argument(1).ToBoolean()
		if fatal && !utf8.Valid(b) {
			Throw(vm, "TypeError", "The encoded data was not valid for encoding utf-8")
		}
		return vm.ToValue(strings.ToValidUTF8(string(b), "�"))
	})
	_ = host.Set("random", func(n int) goja.Value {
		b := make([]byte, n)
		_, _ = io.ReadFull(rand.Reader, b)
		return vm.ToValue(vm.NewArrayBuffer(b))
	})
	_ = host.Set("digest", func(alg string, data goja.Value) goja.Value {
		var h hash.Hash
		switch strings.ToUpper(strings.ReplaceAll(alg, "_", "-")) {
		case "SHA-1":
			h = sha1.New()
		case "SHA-256":
			h = sha256.New()
		case "SHA-384":
			h = sha512.New384()
		case "SHA-512":
			h = sha512.New()
		default:
			Throw(vm, "NotSupportedError", "Unrecognized algorithm name")
		}
		h.Write(bytesOf(vm, data))
		return vm.ToValue(vm.NewArrayBuffer(h.Sum(nil)))
	})
	_ = host.Set("b64enc", func(data goja.Value, urlSafe bool, omitPad bool) string {
		enc := base64.StdEncoding
		if urlSafe {
			enc = base64.URLEncoding
		}
		if omitPad {
			enc = enc.WithPadding(base64.NoPadding)
		}
		return enc.EncodeToString(bytesOf(vm, data))
	})
	_ = host.Set("b64dec", func(s string, urlSafe bool) goja.Value {
		s = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' {
				return -1
			}
			return r
		}, s)
		enc := base64.StdEncoding
		if urlSafe {
			enc = base64.URLEncoding
		}
		s = strings.TrimRight(s, "=")
		b, err := enc.WithPadding(base64.NoPadding).DecodeString(s)
		if err != nil {
			Throw(vm, "SyntaxError", "The string to be decoded is not correctly encoded.")
		}
		return vm.ToValue(vm.NewArrayBuffer(b))
	})
	_ = host.Set("parseURL", func(call goja.FunctionCall) goja.Value {
		return parseURL(vm, call.Argument(0).String(), call.Argument(1))
	})
	_ = host.Set("encodeQuery", func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "%7E", "~") })
	_ = host.Set("decodeQuery", func(s string) string {
		v, err := url.QueryUnescape(s)
		if err != nil {
			return s
		}
		return v
	})
	_ = host.Set("log", func(level, text string) {
		if opts.Log != nil {
			opts.Log(level, text)
		}
	})
	v, err := RunCached(vm, "globals.js", globalsJS)
	if err != nil {
		return fmt.Errorf("jsrt globals: %w", err)
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return fmt.Errorf("jsrt globals: not a function")
	}
	o := vm.NewObject()
	_ = o.Set("console", opts.Console)
	_ = o.Set("noCodeGen", opts.NoCodeGen)
	if _, err := fn(goja.Undefined(), host, o); err != nil {
		return fmt.Errorf("jsrt globals: %w", err)
	}
	return nil
}

// bytesOf reads an ArrayBuffer, a typed array or a DataView.
func bytesOf(vm *goja.Runtime, v goja.Value) []byte {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}
	switch x := v.Export().(type) {
	case goja.ArrayBuffer:
		return x.Bytes()
	case []byte:
		return x
	}
	o := v.ToObject(vm)
	buf := o.Get("buffer")
	if buf == nil || goja.IsUndefined(buf) {
		return nil
	}
	ab, ok := buf.Export().(goja.ArrayBuffer)
	if !ok {
		return nil
	}
	off := int(o.Get("byteOffset").ToInteger())
	n := int(o.Get("byteLength").ToInteger())
	b := ab.Bytes()
	if off < 0 || off+n > len(b) {
		return nil
	}
	return b[off : off+n]
}

// parseURL is the URL constructor's parse: the parts of an absolute URL
// (or of rel against base), or a TypeError.
func parseURL(vm *goja.Runtime, raw string, base goja.Value) goja.Value {
	var u *url.URL
	var err error
	if base != nil && !goja.IsUndefined(base) && !goja.IsNull(base) {
		var b *url.URL
		b, err = url.Parse(strings.TrimSpace(base.String()))
		if err != nil || b.Scheme == "" {
			Throw(vm, "TypeError", "Invalid base URL: "+base.String())
		}
		var r *url.URL
		r, err = url.Parse(strings.TrimSpace(raw))
		if err == nil {
			u = b.ResolveReference(r)
		}
	} else {
		u, err = url.Parse(strings.TrimSpace(raw))
	}
	if err != nil || u == nil || u.Scheme == "" {
		Throw(vm, "TypeError", "Invalid URL: "+raw)
	}
	special := map[string]bool{"http": true, "https": true, "ws": true, "wss": true, "ftp": true, "file": true}
	scheme := strings.ToLower(u.Scheme)
	if special[scheme] && u.Host == "" && scheme != "file" {
		Throw(vm, "TypeError", "Invalid URL: "+raw)
	}
	path := u.EscapedPath()
	if special[scheme] && path == "" {
		path = "/"
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" || scheme == "ws") && port == "80" || (scheme == "https" || scheme == "wss") && port == "443" {
		port = ""
	}
	o := vm.NewObject()
	_ = o.Set("protocol", scheme+":")
	_ = o.Set("username", u.User.Username())
	pw, _ := u.User.Password()
	_ = o.Set("password", pw)
	_ = o.Set("hostname", host)
	_ = o.Set("port", port)
	_ = o.Set("pathname", path)
	q := ""
	if u.RawQuery != "" {
		q = "?" + u.RawQuery
	}
	_ = o.Set("search", q)
	h := ""
	if u.Fragment != "" {
		h = "#" + u.EscapedFragment()
	}
	_ = o.Set("hash", h)
	_ = o.Set("special", special[scheme])
	_ = o.Set("opaque", u.Opaque)
	return o
}
