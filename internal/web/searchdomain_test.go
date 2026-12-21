package web

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// recSearcher records the request the tool hands to its backend.
type recSearcher struct{ got *SearchRequest }

func (recSearcher) Name() string { return "rec" }

func (r recSearcher) Search(_ context.Context, req SearchRequest) (SearchOutcome, error) {
	*r.got = req
	return SearchOutcome{Query: req.Query}, nil
}

// The lists reach the backend (the server tool's allowed_domains and
// blocked_domains, a search service's filters) normalised and without
// repeats, as 2.1.353 sends them (2.1.352 sent them as written and the
// search failed).
func TestSearchToolNormalizesDomains(t *testing.T) {
	var got SearchRequest
	tool := &SearchTool{Searcher: recSearcher{&got}}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"alpha","allowed_domains":["https://Example.com/path?q=1","*.example.org","EXAMPLE.net","https://www.foo.com/","example.org","  spaced.com  ","//Docs.Example.com/Guide#top"]}`)); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://Example.com/path?q=1", "example.org", "EXAMPLE.net", "www.foo.com", "spaced.com", "docs.example.com/Guide"}
	if !reflect.DeepEqual(got.AllowedDomains, want) || got.BlockedDomains != nil {
		t.Fatalf("allowed %q blocked %q, want %q", got.AllowedDomains, got.BlockedDomains, want)
	}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"beta","blocked_domains":["https://Example.com/path","*.example.org","ftp://x.com"]}`)); err != nil {
		t.Fatal(err)
	}
	want = []string{"example.com/path", "example.org", "ftp://x.com"}
	if !reflect.DeepEqual(got.BlockedDomains, want) || got.AllowedDomains != nil {
		t.Fatalf("blocked %q allowed %q, want %q", got.BlockedDomains, got.AllowedDomains, want)
	}
}

// sxh's own filter (backends that do not filter) matches the host of a
// normalised entry, path or not.
func TestDomainMatchNormalized(t *testing.T) {
	for _, d := range []string{"example.com/path", "example.com", "*.example.com", "https://example.com/x?y=1"} {
		if !DomainMatch("docs.example.com", d) || DomainMatch("example.org", d) {
			t.Errorf("DomainMatch with %q", d)
		}
	}
}

// The forms measured against Claude Code 2.1.353 (D353-58): each entry
// was sent as WebSearch's blocked_domains and read back from the
// web_search server tool of the search request
// (docs/cc-parity/captures/cc-2.1.353/websearch-domains/forms-353.json).
func TestNormalizeDomain(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://a1.com", "a1.com"},
		{"https://a2.com/", "a2.com"},
		{"https://A3.com/path", "a3.com/path"},
		{"https://a4.com/path?q=1", "https://a4.com/path?q=1"},
		{"http://a5.com:8080/", "http://a5.com:8080/"},
		{"http://a6.com:8080", "http://a6.com:8080"},
		{"*.a7.org", "a7.org"},
		{"*.A8.org", "a8.org"},
		{"A9.net", "A9.net"},
		{"www.b1.com", "www.b1.com"},
		{"https://www.b2.com", "www.b2.com"},
		{"*.www.b3.com", "www.b3.com"},
		{"https://*.b4.com", "b4.com"},
		{"https://*.b5.com/p", "b5.com/p"},
		{"//b6.com", "b6.com"},
		{"b7.com/path", "b7.com/path"},
		{"B8.com/Path", "B8.com/Path"},
		{"https://b9.com/Path/Sub", "b9.com/Path/Sub"},
		{"https://c1.com/#frag", "c1.com"},
		{"https://user@c2.com/", "https://user@c2.com/"},
		{"HTTPS://C3.com", "c3.com"},
		{"ftp://c4.com", "ftp://c4.com"},
		{"https://c5.com/a b", "https://c5.com/a b"},
		{"*.c6.com/path", "c6.com/path"},
		{"https://c7.com.", "https://c7.com."},
		{" https://c8.com ", "c8.com"},
		{"https://c9.com/path/", "c9.com/path/"},
		{"https://d1.com//", "d1.com//"},
		{"https://d2.com/?", "https://d2.com/?"},
		{"https://d3.com?x=1", "https://d3.com?x=1"},
		{"http://d4.com:80/", "http://d4.com:80/"},
		{"https://d5.com:443/x", "https://d5.com:443/x"},
		{"https://münchen.de/", "xn--mnchen-3ya.de"},
		{"*.", "*."},
		{"*.*.d9.com", "*.*.d9.com"},
		{"https://e1.com/a%20b", "e1.com/a%20b"},
		{"https://e2.com/*", "e2.com"},
		{"*.e3.com.", "*.e3.com."},
		{"https://e4.com/path#frag", "e4.com/path"},
		{"http://e5.com/a/../b", "http://e5.com/a/../b"},
		{"https://e6.com/a?", "https://e6.com/a?"},
		{"e7.com:8080", "e7.com:8080"},
		{"https://e8.com/p;x", "e8.com/p;x"},
		{"  *.e9.com  ", "e9.com"},
		{"*.E10.com/Path", "e10.com/Path"},
		{"https://f1.com/a_b-c.d~e", "f1.com/a_b-c.d~e"},
		{"https://f2.com/a,b", "f2.com/a,b"},
		{"https://f3.com/a=b", "f3.com/a=b"},
		{"https://f4.com/a&b", "f4.com/a&b"},
		{"https://g1.com/a/*", "g1.com/a/*"},
		{"https://g2.com/*/b", "g2.com/*/b"},
		{"*.g3.com/*", "g3.com"},
		{"https://g4.com/a*", "g4.com/a*"},
		{"https://g5.com/a/./b", "g5.com/a/b"},
		{"https://g6.com/a..b", "g6.com/a..b"},
		{"https://g7.com/..", "https://g7.com/.."},
		{"https://g8.com/a/%2e%2e/b", "https://g8.com/a/%2e%2e/b"},
		{"https://g9.com/a\\b", "g9.com/a/b"},
		{"https://h1.com/a\"b", "h1.com/a%22b"},
		{"https://h2.com/a<b", "h2.com/a%3Cb"},
		{"https://h3.com/a|b", "h3.com/a|b"},
		{"https://h4.com/a{b", "h4.com/a%7Bb"},
		{"https://h5.com/é", "h5.com/%C3%A9"},
		{"https://h6.com/a%zz", "h6.com/a%zz"},
		{"https://h7.com:/x", "https://h7.com:/x"},
		{"https://[::1]/x", "https://[::1]/x"},
		{"https://1.2.3.4/x", "1.2.3.4/x"},
		{"https://h8/x", "h8/x"},
		{"https://h9..com/", "https://h9..com/"},
		{"https://-i1.com/", "-i1.com"},
		{"https://i2_x.com/", "i2_x.com"},
		{"*.i4.com:8080", "*.i4.com:8080"},
		{"*.i5.com?x", "*.i5.com?x"},
		{"*.i6.com#f", "i6.com"},
		{"https://i7.com#f", "i7.com"},
		{"**.i9.com", "**.i9.com"},
		{"https://www.*.j2.com", "https://www.*.j2.com"},
		{"http://j3.com/", "j3.com"},
		{"http://j3b.com/p", "j3b.com/p"},
		{"Http://J4.com", "j4.com"},
		{"https:///j5.com", "https:///j5.com"},
		{"https:/j6.com", "https:/j6.com"},
		{"https://j7.com/a//b", "j7.com/a//b"},
		{"https://j9.com/#", "j9.com"},
		{"https://k1.com/a%2Fb", "k1.com/a%2Fb"},
		{"https://k3.com/a+b", "k3.com/a+b"},
		{"https://k4.com/a:b", "k4.com/a:b"},
		{"https://k5.com/a@b", "k5.com/a@b"},
		{"https://k6.com/a!b$c'd(e)f", "k6.com/a!b$c'd(e)f"},
		{"https://k7.com/a[b]", "k7.com/a[b]"},
		{"https://k8.com/a^b", "k8.com/a%5Eb"},
		{"https://k9.com/a`b", "k9.com/a%60b"},
		{"https://l1.com/a\tb", "https://l1.com/a\tb"},
		{"*.l2.com/", "l2.com"},
		{"*.L3.com/#x", "l3.com"},
		{"//L4.com/P", "l4.com/P"},
		{"//*.l5.com", "l5.com"},
		{"*.//l6.com", "*.//l6.com"},
		{"*.https://l7.com", "*.https://l7.com"},
		{"https://l8.com/*/", "l8.com/*/"},
		{"https://l9.com/**", "l9.com"},
		{"*.m1.com/a/*", "m1.com/a/*"},
		{"https://m2.com/.", "m2.com"},
		{"https://m3.com/a/..", "https://m3.com/a/.."},
	} {
		if got := NormalizeDomain(tc.in); got != tc.want {
			t.Errorf("NormalizeDomain(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Every form of the capture, read from the file itself, so that the
// test and the measurement cannot drift apart (D353-58).
func TestNormalizeDomainCaptureForms(t *testing.T) {
	raw, err := os.ReadFile("../../docs/cc-parity/captures/cc-2.1.353/websearch-domains/forms-353.json")
	if err != nil {
		t.Fatal(err)
	}
	var forms []struct{ In, Out string }
	if err := json.Unmarshal(raw, &forms); err != nil || len(forms) < 100 {
		t.Fatalf("forms: %d, %v", len(forms), err)
	}
	for _, f := range forms {
		if got := NormalizeDomain(f.In); got != f.Out {
			t.Errorf("NormalizeDomain(%q) = %q, Claude Code 2.1.353 sent %q", f.In, got, f.Out)
		}
	}
}
