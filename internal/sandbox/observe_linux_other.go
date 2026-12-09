//go:build linux && !amd64 && !arm64

package sandbox

// observedCalls is empty: no filter is known for this architecture.
var observedCalls []observedCall
