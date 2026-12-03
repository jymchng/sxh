package providers

import "context"

// Unconfigured is the placeholder provider of a daemon that has no model
// provider configured (a first run without an API key or a provider in
// the configuration file). It never produces model output: every call
// fails with the configured explanation, and the application layer
// rejects turn.submit before a turn is created.
type Unconfigured struct {
	name string
	msg  string
}

// NewUnconfigured creates the placeholder under the given provider name;
// msg tells the user how to configure a provider.
func NewUnconfigured(name, msg string) *Unconfigured {
	return &Unconfigured{name: name, msg: msg}
}

// Name implements Provider.
func (u *Unconfigured) Name() string { return u.name }

// Models implements Provider: there are none.
func (u *Unconfigured) Models() []string { return nil }

// Message is the explanation returned by every call.
func (u *Unconfigured) Message() string { return u.msg }

// CreateResponse implements Provider: it always fails, without retry.
func (u *Unconfigured) CreateResponse(context.Context, Request) (Stream, error) {
	return nil, &Error{Provider: u.name, Kind: ErrAuth, Retryable: false, Msg: u.msg}
}
