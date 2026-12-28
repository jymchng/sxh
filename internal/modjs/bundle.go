// Package modjs turns a mod's hooks module (TypeScript, TSX, JSX or
// JavaScript, ES modules) into a script goja runs, with esbuild's Go API:
// types stripped, classic JSX against h and Fragment, the plugin's own
// files bundled, "claude-code" and "claude-code/testing" served by the
// host, and what goja lacks (async generators) lowered. It also runs the
// static scan Claude Code runs at load and in `plugin validate` (scan.go).
//
// It imports no daemon package.
package modjs

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

// Extensions a hooks module and the files it imports may have.
var Extensions = []string{".ts", ".tsx", ".jsx", ".js", ".mjs", ".cjs", ".mts", ".cts"}

// HostModules are the bare module names the host serves, each read from
// a global the host sets before the bundle runs.
var HostModules = map[string]string{
	"claude-code":         "__claudeCode",
	"claude-code/testing": "__claudeCodeTesting",
	"claude-code/shader":  "__claudeCodeShader",
}

// hostExports lists the value exports of each host module.
var hostExports = map[string][]string{
	"claude-code":         {"atom", "derive", "memberOf", "read", "update"},
	"claude-code/testing": {"test", "describe", "expect", "mock", "tier"},
	"claude-code/shader":  {},
}

// Options configure a build.
type Options struct {
	// Root is the plugin folder; no import may leave it.
	Root string
	// Entry is the hooks module (absolute, or relative to Root).
	Entry string
	// Testing allows "claude-code/testing" (a test file).
	Testing bool
}

// Bundle is a built module.
type Bundle struct {
	// Code is a script that evaluates to a Promise of the entry's exports
	// (an object), with an inline source map.
	Code string
	// Files are the plugin files in the import graph, absolute, sorted.
	Files []string
	// Digest is the sha256 of the files' contents (cache key).
	Digest string
	// Entry is the entry file, absolute.
	Entry string
}

// LoadError is a module that does not build: Text is Claude Code's
// reason, after "hooks module did not load: ".
type LoadError struct{ Text string }

func (e *LoadError) Error() string { return e.Text }

var (
	cacheMu sync.Mutex
	cache   = map[string]*Bundle{}
)

// Build bundles a hooks module. A build is cached by the digest of every
// file it read; a changed file builds again.
func Build(opts Options) (*Bundle, error) {
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	entry := opts.Entry
	if !filepath.IsAbs(entry) {
		entry = filepath.Join(root, entry)
	}
	key := cacheKey(root, entry, opts.Testing)
	cacheMu.Lock()
	if b, ok := cache[key]; ok && digestFiles(b.Files) == b.Digest {
		cacheMu.Unlock()
		return b, nil
	}
	cacheMu.Unlock()
	b, err := build(root, entry, opts.Testing)
	if err != nil {
		return nil, err
	}
	cacheMu.Lock()
	cache[key] = b
	cacheMu.Unlock()
	return b, nil
}

func cacheKey(root, entry string, testing bool) string {
	return fmt.Sprintf("%s\x00%s\x00%v", root, entry, testing)
}

func digestFiles(files []string) string {
	h := sha256.New()
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			h.Write([]byte("\x00missing\x00" + f))
			continue
		}
		h.Write([]byte(f))
		h.Write([]byte{0})
		h.Write(b)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// AllowedExt reports whether a file may be part of a hooks module.
func AllowedExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range Extensions {
		if e == ext {
			return true
		}
	}
	return false
}

func loaderFor(path string) api.Loader {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ts", ".mts", ".cts":
		return api.LoaderTS
	case ".tsx":
		return api.LoaderTSX
	case ".jsx":
		return api.LoaderJSX
	default:
		return api.LoaderJS
	}
}

// inside reports whether p is root or under it.
func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// rel is p relative to root with "/" separators.
func rel(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(r)
}

// Supported is what esbuild must lower for goja: async generators (and
// the for-await they come with) are the one gap; everything else goja
// runs as written. Top-level await is kept: the bundle runs inside an
// async function.
var Supported = map[string]bool{
	"async-generator": false,
	"top-level-await": true,
}

func build(root, entry string, testing bool) (*Bundle, error) {
	if !inside(root, entry) {
		return nil, &LoadError{Text: entry + " resolves outside the plugin's folder"}
	}
	if !AllowedExt(entry) {
		return nil, &LoadError{Text: entry + " is not a .ts .tsx .jsx .js .mjs .cjs .mts or .cts file"}
	}
	var files []string
	var fileMu sync.Mutex
	plugin := api.Plugin{
		Name: "sxh-mod",
		Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				if a.Kind == api.ResolveEntryPoint {
					return api.OnResolveResult{}, nil
				}
				if a.Kind == api.ResolveJSDynamicImport {
					return api.OnResolveResult{}, errors.New(dynamicImport)
				}
				if a.Kind == api.ResolveJSRequireCall || a.Kind == api.ResolveJSRequireResolve {
					return api.OnResolveResult{}, fmt.Errorf("require(%q): a hooks module is an ES module; it imports its own files with an import declaration", a.Path)
				}
				if _, ok := HostModules[a.Path]; ok {
					if a.Path == "claude-code/testing" && !testing {
						return api.OnResolveResult{}, errors.New(`"claude-code/testing" is for test files; a hooks module imports "claude-code"`)
					}
					return api.OnResolveResult{Path: a.Path, Namespace: "claude-code"}, nil
				}
				if strings.Contains(a.Path, `\`) {
					return api.OnResolveResult{}, fmt.Errorf("%q: its path contains a backslash, which is not resolved reliably on this platform", a.Path)
				}
				if !strings.HasPrefix(a.Path, "./") && !strings.HasPrefix(a.Path, "../") && a.Path != "." && a.Path != ".." && !strings.HasPrefix(a.Path, "/") {
					return api.OnResolveResult{}, fmt.Errorf("%q: a hooks module imports only its plugin's own files, by a relative path, and \"claude-code\"", a.Path)
				}
				target := a.Path
				if !filepath.IsAbs(target) {
					target = filepath.Join(a.ResolveDir, target)
				}
				if !inside(root, target) {
					return api.OnResolveResult{}, fmt.Errorf("%q resolves outside the plugin's folder", a.Path)
				}
				return api.OnResolveResult{}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "claude-code"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				src := hostModuleSource(a.Path)
				return api.OnLoadResult{Contents: &src, Loader: api.LoaderJS}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "file"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				p := a.Path
				real, err := filepath.EvalSymlinks(p)
				if err != nil {
					return api.OnLoadResult{}, fmt.Errorf("%s: it could not be resolved (%v)", rel(root, p), err)
				}
				if !inside(root, real) {
					return api.OnLoadResult{}, fmt.Errorf("%s resolves outside the plugin's folder", rel(root, p))
				}
				if !AllowedExt(p) {
					return api.OnLoadResult{}, fmt.Errorf("%s is not a .ts .tsx .jsx .js .mjs .cjs .mts or .cts file", rel(root, p))
				}
				b, err := os.ReadFile(real)
				if err != nil {
					return api.OnLoadResult{}, err
				}
				fileMu.Lock()
				files = append(files, p)
				fileMu.Unlock()
				src := string(b)
				return api.OnLoadResult{Contents: &src, Loader: loaderFor(p), ResolveDir: filepath.Dir(p)}, nil
			})
		},
	}
	res := api.Build(api.BuildOptions{
		EntryPoints:    []string{entry},
		AbsWorkingDir:  root,
		Bundle:         true,
		Write:          false,
		Outfile:        "mod.js",
		Format:         api.FormatESModule,
		Platform:       api.PlatformNeutral,
		Target:         api.ESNext,
		Supported:      Supported,
		JSX:            api.JSXTransform,
		JSXFactory:     "h",
		JSXFragment:    "Fragment",
		Sourcemap:      api.SourceMapExternal,
		SourcesContent: api.SourcesContentInclude,
		Metafile:       true,
		LogLevel:       api.LogLevelSilent,
		Charset:        api.CharsetUTF8,
		Plugins:        []api.Plugin{plugin},
		MainFields:     []string{"module", "main"},
		Conditions:     []string{"import"},
		TsconfigRaw:    `{"compilerOptions":{"jsx":"react","jsxFactory":"h","jsxFragmentFactory":"Fragment","useDefineForClassFields":true,"verbatimModuleSyntax":false}}`,
	})
	if len(res.Errors) > 0 {
		return nil, &LoadError{Text: buildErrorText(root, res.Errors[0])}
	}
	var code, smap []byte
	for _, f := range res.OutputFiles {
		if strings.HasSuffix(f.Path, ".map") {
			smap = f.Contents
		} else {
			code = f.Contents
		}
	}
	sort.Strings(files)
	script, err := wrap(string(code), smap)
	if err != nil {
		return nil, &LoadError{Text: err.Error()}
	}
	return &Bundle{Code: script, Files: files, Digest: digestFiles(files), Entry: entry}, nil
}

const dynamicImport = `a dynamic import(); a hooks module imports its own files with an import declaration, as in import { name } from "./file.js"`

func hostModuleSource(name string) string {
	g := HostModules[name]
	var b strings.Builder
	fmt.Fprintf(&b, "const m = globalThis[%q] || {};\n", g)
	for _, e := range hostExports[name] {
		fmt.Fprintf(&b, "export const %s = m.%s;\n", e, e)
	}
	b.WriteString("export default m;\n")
	return b.String()
}

// buildErrorText is Claude Code's "<path> does not parse: <message>
// (line L, column C)" for a syntax error, else the message.
func buildErrorText(root string, m api.Message) string {
	text := m.Text
	if m.PluginName != "" {
		// A refusal of the resolver: name the importing file.
		if m.Location != nil {
			return fmt.Sprintf("%s: %s", absOf(root, m.Location.File), text)
		}
		return text
	}
	if strings.HasPrefix(text, "Could not resolve") && m.Location != nil {
		return fmt.Sprintf("%s: %s", absOf(root, m.Location.File), text)
	}
	if m.Location != nil {
		abs := absOf(root, m.Location.File)
		return abs + " does not parse: " + parseErrorText(abs, text, m.Location.LineText, m.Location.Line, m.Location.Column)
	}
	return text
}

var quotedToken = regexp.MustCompile(`^(Unexpected|Expected) "([^"]+)"`)

// parseErrorText is a syntax error as Claude Code 2.1.358 words it
// (live, capture cc-2.1.358/extensions-runtime, case md2). A JavaScript
// file is read by a parser that says "Unexpected token (3:0)" and
// "Unterminated string constant (2:12)": line, then the column counted
// from 0, of the string's opening quote for the second. A TypeScript
// file says `Unexpected = (line 2, column 10)`. col counts from 0.
func parseErrorText(file, text, lineText string, line, col int) string {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".ts", ".tsx", ".mts", ".cts":
		text = quotedToken.ReplaceAllString(text, "$1 $2")
		return fmt.Sprintf("%s (line %d, column %d)", text, line, col+1)
	}
	switch {
	case strings.HasPrefix(text, "Unterminated string literal"):
		text = "Unterminated string constant"
		if col <= len(lineText) {
			if i := strings.LastIndexAny(lineText[:col], "\"'"); i >= 0 {
				col = i
			}
		}
	case strings.HasPrefix(text, "Expected "), strings.HasPrefix(text, "Unexpected "):
		text = "Unexpected token"
	}
	return fmt.Sprintf("%s (%d:%d)", text, line, col)
}

func absOf(root, f string) string {
	if f == "" || filepath.IsAbs(f) {
		return f
	}
	return filepath.Join(root, filepath.FromSlash(f))
}

// exportRE finds esbuild's closing export statement of an ES module
// bundle: `export {\n  a as b,\n  c\n};`.
var exportRE = regexp.MustCompile(`(?m)^export \{([^}]*)\};?\s*$`)

// wrap makes the ES module bundle a script: the body runs in an async
// function (top-level await allowed) and its export statement becomes
// the function's return value. The source map moves one line down.
func wrap(code string, smap []byte) (string, error) {
	code = strings.TrimRight(code, "\n")
	// Drop esbuild's own sourceMappingURL comment.
	if i := strings.LastIndex(code, "\n//# sourceMappingURL="); i >= 0 {
		code = code[:i]
	}
	ret := "return {};"
	locs := exportRE.FindAllStringSubmatchIndex(code, -1)
	if len(locs) > 0 {
		loc := locs[len(locs)-1]
		inner := code[loc[2]:loc[3]]
		var parts []string
		for _, p := range strings.Split(inner, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			local, exported := p, p
			if i := strings.Index(p, " as "); i >= 0 {
				local, exported = strings.TrimSpace(p[:i]), strings.TrimSpace(p[i+4:])
			}
			exported = strings.Trim(exported, `"`)
			k, _ := json.Marshal(exported)
			parts = append(parts, fmt.Sprintf("%s: %s", k, local))
		}
		ret = "return Object.freeze({ __proto__: null, " + strings.Join(parts, ", ") + " });"
		code = code[:loc[0]] + strings.Repeat("\n", strings.Count(code[loc[0]:loc[1]], "\n")) + code[loc[1]:]
	}
	out := "(async () => { 'use strict';\n" + code + "\n" + ret + "\n})()"
	if len(smap) > 0 {
		var m map[string]any
		if err := json.Unmarshal(smap, &m); err == nil {
			if s, ok := m["mappings"].(string); ok {
				m["mappings"] = ";" + s
			}
			b, _ := json.Marshal(m)
			out += "\n//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString(b)
		}
	}
	return out, nil
}
