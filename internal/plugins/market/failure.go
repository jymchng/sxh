package market

import (
	"errors"
	"fmt"
)

// Failure is an error of a plugin command with the "failureCode" Claude
// Code 2.1.358 gives it under --json, and the members that follow it
// there. The codes are the ones seen live
// (docs/cc-parity/captures/cc-2.1.358/extensions-cli).
type Failure struct {
	Code string
	Text string
	// PluginID and Scope are reported when the command had resolved them.
	PluginID, Scope string
	// More are the members after failureCode, in order.
	More []Field
}

// Field is one member of a --json line.
type Field struct {
	Key   string
	Value any
}

func (f *Failure) Error() string { return f.Text }

func failf(code, format string, a ...any) *Failure {
	return &Failure{Code: code, Text: fmt.Sprintf(format, a...)}
}

// AsFailure returns the Failure in err's chain.
func AsFailure(err error) (*Failure, bool) {
	var f *Failure
	ok := errors.As(err, &f)
	return f, ok
}

// Failure codes of Claude Code 2.1.358.
const (
	CodeNotFound            = "not_found"
	CodeSourceMissing       = "source_missing"
	CodeValidation          = "error_validation"
	CodeNotInstalled        = "not_installed"
	CodeNotInstalledAtScope = "not_installed_at_scope"
	CodeAmbiguous           = "ambiguous_marketplace"
	CodeAlready             = "already_in_goal_state"
	CodeRequired            = "required_by_dependents"
	CodeEnabledAtProject    = "enabled_at_project_scope"
	CodeInvalidSource       = "invalid_source"
	CodeNotConfigured       = "not_configured"
)
