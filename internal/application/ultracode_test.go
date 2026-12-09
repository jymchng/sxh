package application_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
)

// CMD-56: session.configure ultracode is the session's switch; turning it
// on is refused while dynamic workflows are off.
func TestConfigureUltracode(t *testing.T) {
	app := newServices(t)
	ctx := context.Background()
	sess, _ := app.SessionCreate(ctx, "u", filepath.Join(t.TempDir(), "ws"), "")
	for _, v := range []string{"true", "false", ""} {
		if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{application.ConfigUltracode: v}, "me"); err != nil {
			t.Fatalf("ultracode %q: %v", v, err)
		}
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{application.ConfigUltracode: "yes"}, "me"); !errors.Is(err, application.ErrInvalidConfig) {
		t.Fatalf("bad value: %v", err)
	}
	t.Setenv("CLAUDE_CODE_WORKFLOWS", "0")
	_, err := app.SessionConfigure(ctx, sess.ID, map[string]string{application.ConfigUltracode: "true"}, "me")
	if err == nil || !strings.Contains(err.Error(), "Ultracode needs dynamic workflows turned on (see /config)") {
		t.Fatalf("workflows off: %v", err)
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{application.ConfigUltracode: "false"}, "me"); err != nil {
		t.Fatalf("off while workflows off: %v", err)
	}
}
