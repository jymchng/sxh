package sandbox

import "testing"

// A host of the ask list is asked about although an allowed entry covers
// it; an answer opens it, a deny entry beats both.
func TestProxyAskFirst(t *testing.T) {
	p := NewProxy(func() ([]string, []string) { return []string{"*.a.test"}, []string{"no.*.test"} })
	granted := []string{}
	p.SetAskFirst(func() ([]string, []string) { return []string{"x.a.test", "no.a.test"}, granted })
	check := func(host string, want bool, why string) {
		t.Helper()
		if ok, _, _, w := p.check("", host, 443); ok != want || w != why {
			t.Errorf("%s: %v %q", host, ok, w)
		}
	}
	check("y.a.test", true, "")
	check("x.a.test", false, WhyNotAllowed)
	granted = []string{"x.a.test", "no.a.test"}
	check("x.a.test", true, "")
	check("no.a.test", false, WhyDenyList)
}
