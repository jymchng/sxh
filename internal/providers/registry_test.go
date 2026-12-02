package providers

import (
	"context"
	"errors"
	"testing"
)

func TestRegistryRegistration(t *testing.T) {
	r := NewRegistry("fake")
	r.Register(named{name: "fake"})
	if _, err := r.Get("fake"); err != nil {
		t.Fatalf("get: %v", err)
	}
	if _, err := r.Get("nope"); err == nil {
		t.Fatal("unknown provider must fail")
	}
	d, err := r.Default()
	if err != nil || d.Name() != "fake" {
		t.Fatalf("default: %v %s", err, nameOf(d))
	}
	if r.DefaultName() != "fake" {
		t.Fatal("default name")
	}
	if names := r.Names(); len(names) != 1 || names[0] != "fake" {
		t.Fatalf("names: %v", names)
	}
}

// named wraps a provider with an explicit name.
type named struct {
	name  string
	inner Provider
}

func (n named) Name() string { return n.name }
func (n named) Models() []string {
	if n.inner == nil {
		return nil
	}
	return n.inner.Models()
}
func (named) CreateResponse(context.Context, Request) (Stream, error) { return nil, errors.New("stub") }

func nameOf(p Provider) string {
	if p == nil {
		return ""
	}
	return p.Name()
}
