package dialogs

import "testing"

// TestSignInConfirmPayload (D353-98): the card is drawn for purpose
// sign_in_confirm, and, from a daemon that sends no purpose, for the
// empty form of a server's authenticate tool; never for a url request,
// a form with fields or another purpose.
func TestSignInConfirmPayload(t *testing.T) {
	for _, tc := range []struct {
		purpose, mode, tool string
		fields              int
		want                bool
	}{
		{"sign_in_confirm", "form", "mcp__osrv__authenticate", 0, true},
		{"sign_in_confirm", "form", "", 0, true},
		{"", "form", "mcp__osrv__authenticate", 0, true},
		{"", "form", "mcp__osrv__hello", 0, false},
		{"sign_in_confirm", "form", "mcp__osrv__authenticate", 1, false},
		{"sign_in_confirm", "url", "mcp__osrv__authenticate", 0, false},
		{"sign_in", "form", "mcp__osrv__authenticate", 0, false},
	} {
		if got := SignInConfirm(tc.purpose, tc.mode, tc.tool, tc.fields); got != tc.want {
			t.Errorf("SignInConfirm(%q, %q, %q, %d) = %v", tc.purpose, tc.mode, tc.tool, tc.fields, got)
		}
	}
}
