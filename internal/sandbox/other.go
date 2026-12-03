//go:build !linux && !darwin

package sandbox

import "context"

func probe(_ context.Context, _ Options) (Status, platform) {
	return Status{Errors: []string{"sxh has no command sandbox on this platform"}}, nil
}

func lookup(o Options) Status {
	st, _ := probe(context.Background(), o)
	return st
}
