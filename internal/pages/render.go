package pages

import (
	"bytes"
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	gmhtml "github.com/yuin/goldmark/renderer/html"
)

// The document skeleton Claude Code 2.1.337 wraps a page in at publish
// time: a charset and viewport meta (viewport-fit=cover) and its small
// reset, then the page content in the body.
const (
	skeletonHead = `<!doctype html><html><head><meta charset=utf8><meta name=viewport content="width=device-width,initial-scale=1,viewport-fit=cover">`
	resetCSS     = `<style>:root{color-scheme:light;box-sizing:border-box;padding-top:env(safe-area-inset-top,0px);padding-bottom:env(safe-area-inset-bottom,0px)}html{scroll-padding-top:env(safe-area-inset-top,0px)}body{margin:0;padding:0;font:14px -apple-system,BlinkMacSystemFont,sans-serif;background:#fff;color:#000}img{max-width:100%}[hidden]:not([hidden=until-found i]){display:none!important}</style>`
	skeletonBody = `</head><body>`
	skeletonEnd  = `</body></html>`
	// Skeleton is the prefix of a wrapped page.
	Skeleton = skeletonHead + resetCSS + skeletonBody
)

// markdownCSS is Claude Code's style of a published Markdown page.
const markdownCSS = `<style>:root{color-scheme:light dark;--md-bg:#fff;--md-text:rgba(0,0,0,.8);--md-muted:rgba(0,0,0,.6);--md-fill:rgba(0,0,0,.04);--md-fill-strong:rgba(0,0,0,.06);--md-rule:rgba(0,0,0,.1);--md-rule-strong:rgba(0,0,0,.16);--md-link:hsl(210 100% 45%)}@media (prefers-color-scheme:dark){:root:where(:not([data-theme="light"])){--md-bg:#0d0d0d;--md-text:rgba(255,255,255,.85);--md-muted:rgba(255,255,255,.6);--md-fill:rgba(255,255,255,.06);--md-fill-strong:rgba(255,255,255,.09);--md-rule:rgba(255,255,255,.14);--md-rule-strong:rgba(255,255,255,.22);--md-link:hsl(210 100% 72%)}}:root[data-theme="dark"]{color-scheme:dark;--md-bg:#0d0d0d;--md-text:rgba(255,255,255,.85);--md-muted:rgba(255,255,255,.6);--md-fill:rgba(255,255,255,.06);--md-fill-strong:rgba(255,255,255,.09);--md-rule:rgba(255,255,255,.14);--md-rule-strong:rgba(255,255,255,.22);--md-link:hsl(210 100% 72%)}:root[data-theme="light"]{color-scheme:light}@media print{:root,:root[data-theme="dark"]{color-scheme:light;--md-bg:#fff;--md-text:rgba(0,0,0,.8);--md-muted:rgba(0,0,0,.6);--md-fill:rgba(0,0,0,.04);--md-fill-strong:rgba(0,0,0,.06);--md-rule:rgba(0,0,0,.1);--md-rule-strong:rgba(0,0,0,.16);--md-link:hsl(210 100% 45%)}}body{background:var(--md-bg);color:var(--md-text);max-width:720px;margin:0 auto;padding:32px;display:flex;flex-direction:column;gap:10px;font:14px/1.55 -apple-system,BlinkMacSystemFont,'SF Pro','Segoe UI',sans-serif;overflow-wrap:break-word}body>:first-child{margin-top:0}h1,h2,h3,h4,h5,h6{margin:6px 0 0;line-height:1.25;font-weight:600;text-wrap:balance}h1{font-size:1.35em}h2{font-size:1.15em;color:var(--md-muted)}h3,h4,h5,h6{font-size:1em}p,ul,ol,blockquote,table,pre,hr{margin:0}strong{font-weight:600}a{color:var(--md-link);text-decoration:none}a:hover{text-decoration:underline}ul,ol{display:flex;flex-direction:column;gap:6px;padding-left:22px}ul{list-style:disc}ol{list-style:decimal}:is(li,td,th)>*+:is(p,ul,ol,blockquote){margin-top:6px}blockquote{display:flex;flex-direction:column;gap:10px;border-left:2px solid var(--md-rule);padding-left:10px;color:var(--md-muted)}:not(pre)>code{background:var(--md-fill);padding:1px 3px;border-radius:4px;font:.92em 'SF Mono',ui-monospace,Menlo,Consolas,monospace}a>code{background:none;color:inherit}pre{background:var(--md-fill);padding:10px 12px;border-radius:6px;overflow-x:auto;font:12px/1.5 'SF Mono',ui-monospace,Menlo,Consolas,monospace;margin-block:4px}pre code{background:none;padding:0;font:inherit}table{width:100%;border-collapse:separate;border-spacing:2px;font:inherit}th,td{padding:6px 8px;border-radius:3px;text-align:left;vertical-align:top}th{background:var(--md-fill-strong);font-weight:600}td{background:var(--md-fill)}:is(th,td) :not(pre)>code{background:transparent}hr{border:0;border-top:1px solid var(--md-rule-strong);margin-block:10px}img{max-width:100%;height:auto;border-radius:4px}</style>`

// mermaidScript renders <pre class="mermaid"> blocks (Claude Code's
// viewer renders them natively; sxh's pages load Mermaid from jsDelivr,
// which the pages' CSP allows).
const mermaidScript = `<script type=module>import m from"https://cdn.jsdelivr.net/npm/mermaid@11.4.1/dist/mermaid.esm.min.mjs";m.initialize({startOnLoad:false});m.run()</script>`

var (
	doctypeRE = regexp.MustCompile(`(?is)^\s*(<!doctype|<html)`)
	titleRE   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

// WrapHTML wraps page content in the skeleton. A file that already
// carries the skeleton (a page that republished itself) has it
// replaced instead of nested; a full document is kept as it is.
func WrapHTML(content []byte) []byte {
	s := string(content)
	if strings.HasPrefix(s, Skeleton) {
		s = strings.TrimSuffix(strings.TrimPrefix(s, Skeleton), skeletonEnd)
	} else if doctypeRE.MatchString(s) {
		return content
	}
	return []byte(Skeleton + s + skeletonEnd)
}

// Unwrap returns the content a wrapped page was published from.
func Unwrap(page []byte) []byte {
	s := string(page)
	if strings.HasPrefix(s, Skeleton) && strings.HasSuffix(s, skeletonEnd) {
		return []byte(strings.TrimSuffix(strings.TrimPrefix(s, Skeleton), skeletonEnd))
	}
	return page
}

// TitleOf reads a page's <title> from its first 8 KB.
func TitleOf(content []byte) string {
	head := content
	if len(head) > MaxTitleScan {
		head = head[:MaxTitleScan]
	}
	m := titleRE.FindSubmatch(head)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(string(m[1])))
}

var mdRenderer = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(gmhtml.WithUnsafe()),
)

// RenderMarkdown renders a Markdown page as Claude Code does: its own
// style, the title from its filename.
func RenderMarkdown(src []byte, title string) ([]byte, error) {
	var body bytes.Buffer
	if err := mdRenderer.Convert(src, &body); err != nil {
		return nil, err
	}
	out := mermaidFenceRE.ReplaceAllString(body.String(), `<pre class="mermaid">$1</pre>`)
	return WrapHTML([]byte("<title>" + html.EscapeString(title) + "</title>" + markdownCSS + out)), nil
}

var mermaidFenceRE = regexp.MustCompile(`(?s)<pre><code class="language-mermaid">(.*?)</code></pre>`)

// WithMermaid adds the Mermaid loader to a page that has diagrams.
func WithMermaid(page []byte) []byte {
	if !bytes.Contains(page, []byte(`class="mermaid"`)) || bytes.Contains(page, []byte("mermaid.esm.min.mjs")) {
		return page
	}
	if i := bytes.LastIndex(page, []byte(skeletonEnd)); i >= 0 {
		return append(append(append([]byte{}, page[:i]...), mermaidScript...), page[i:]...)
	}
	return append(append([]byte{}, page...), mermaidScript...)
}
