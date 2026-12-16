package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
)

// stopGateModule's Recover (the Ready phase) blocks until its context
// ends or release is closed, then returns fail.
type stopGateModule struct {
	entered chan struct{}
	release chan struct{}
	fail    error
}

func (*stopGateModule) Name() string                     { return "test_stop_gate" }
func (*stopGateModule) Init(*application.Services) error { return nil }
func (m *stopGateModule) Recover(ctx context.Context) error {
	close(m.entered)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.release:
		return m.fail
	}
}
func (*stopGateModule) Close(context.Context) error { return nil }

func openGated(t *testing.T, fail error) (*application.Services, *stopGateModule) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false
	cfg.Agents.AutoName = &noTitle
	cfg.DataDir = dir
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	mod := &stopGateModule{entered: make(chan struct{}), release: make(chan struct{}), fail: fail}
	app, err := application.Open(context.Background(), &cfg, observability.NewNopLogger(), application.Options{Modules: []application.Module{mod}})
	if err != nil {
		t.Fatal(err)
	}
	return app, mod
}

// PERF-BOOT-11: a stop during the Ready phase (the signal's context
// cancelled, or Close) cancels it, and Start says it was stopped
// (ErrStartStopped), not that the start failed; a failure of the phase
// is still reported as itself.
func TestStartStoppedDuringReady(t *testing.T) {
	for _, how := range []string{"signal", "close"} {
		t.Run(how, func(t *testing.T) {
			app, mod := openGated(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			startErr := make(chan error, 1)
			go func() { startErr <- app.Start(ctx) }()
			<-mod.entered
			closed := make(chan error, 1)
			switch how {
			case "signal":
				cancel()
			case "close":
				go func() { closed <- app.Close(context.Background()) }()
			}
			select {
			case err := <-startErr:
				if !errors.Is(err, application.ErrStartStopped) {
					t.Fatalf("Start: %v, want ErrStartStopped", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the stop did not end the Ready phase")
			}
			if how == "signal" {
				_ = app.Close(context.Background())
			} else if err := <-closed; err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
	t.Run("failure", func(t *testing.T) {
		app, mod := openGated(t, errors.New("boom"))
		startErr := make(chan error, 1)
		go func() { startErr <- app.Start(context.Background()) }()
		<-mod.entered
		close(mod.release)
		err := <-startErr
		if err == nil || errors.Is(err, application.ErrStartStopped) || !strings.Contains(err.Error(), "modules: recover test_stop_gate: boom") {
			t.Fatalf("Start: %v, want the module's failure", err)
		}
		_ = app.Close(context.Background())
	})
}
