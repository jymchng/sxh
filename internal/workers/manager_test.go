package workers

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

func newManager(t *testing.T, cfg Config) (*Manager, *sqlite.DB, *sqlite.Repos) {
	t.Helper()
	db, err := sqlite.Open(context.Background(), fmt.Sprintf("file:sxh_wrk_%s?mode=memory&cache=shared", randHex()), time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)
	m := NewManager(db, repos, cfg, observability.NewNopLogger(), observability.NewRegistry())
	return m, db, repos
}

func randHex() string {
	var b [6]byte
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return string(b[:])
}

func TestSubmitRunsJobAndReleases(t *testing.T) {
	m, db, repos := newManager(t, DefaultConfig())
	done := make(chan error, 1)
	job := func(ctx context.Context, lease Lease) error {
		// The lease must be valid during the run.
		ok, err := m.Validate(ctx, db.SQL(), lease.ExecutionID, lease.Token)
		if err != nil || !ok {
			t.Errorf("lease invalid during run: %v %v", ok, err)
		}
		close(done)
		return nil
	}
	exe := "exe_" + randHex()
	if err := m.Submit(context.Background(), exe, job); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("job did not run")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !m.Running(exe) && m.ActiveCount() == 0 {
			// Lease must be released and worker back to idle.
			n, _ := repos.Leases.CountTx(context.Background(), db.SQL())
			if n != 0 {
				t.Fatalf("lease not released: %d", n)
			}
			workers, _ := repos.Workers.ListTx(context.Background(), db.SQL())
			if len(workers) != 1 || workers[0].Status != worker.Idle {
				t.Fatalf("worker state: %+v", workers)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not clean up")
}

func TestFencingRejectsStaleWorker(t *testing.T) {
	// First manager: long heartbeat so the lease is not renewed.
	m1, db, _ := newManager(t, Config{LeaseTTL: 120 * time.Millisecond, HeartbeatInterval: 10 * time.Second, MaxConcurrent: 4})
	leaseCh := make(chan Lease, 1)
	hold := make(chan struct{})
	m1.Submit(context.Background(), "exe_fencing", func(ctx context.Context, lease Lease) error {
		leaseCh <- lease
		<-hold
		return nil
	})
	lease1 := <-leaseCh

	// Wait past expiry, then take over from a second manager.
	time.Sleep(200 * time.Millisecond)
	m2, _, _ := newManagerWithDB(t, db)
	var staleValid, newValid bool
	err := m2.Submit(context.Background(), "exe_fencing", func(ctx context.Context, lease Lease) error {
		// Checks happen inside the live run, before any release.
		staleValid, _ = m1.Validate(ctx, db.SQL(), "exe_fencing", lease1.Token)
		newValid, _ = m1.Validate(ctx, db.SQL(), "exe_fencing", lease.Token)
		return nil
	})
	if err != nil {
		t.Fatalf("takeover submit: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && m2.Running("exe_fencing") {
		time.Sleep(10 * time.Millisecond)
	}
	if staleValid {
		t.Fatal("stale token must be invalid after takeover")
	}
	if !newValid {
		t.Fatal("current token must be valid during its own run")
	}
	close(hold)
}

func TestSubmitRejectsLiveLease(t *testing.T) {
	m, _, _ := newManager(t, Config{LeaseTTL: 10 * time.Second, HeartbeatInterval: 2 * time.Second, MaxConcurrent: 4})
	release := make(chan struct{})
	_ = m.Submit(context.Background(), "exe_busy", func(ctx context.Context, lease Lease) error {
		<-release
		return nil
	})
	time.Sleep(50 * time.Millisecond)
	err := m.Submit(context.Background(), "exe_busy", func(ctx context.Context, lease Lease) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "capacity") {
		t.Fatalf("live lease submit: %v", err)
	}
	close(release)
}

func TestCancelRunningJob(t *testing.T) {
	m, _, _ := newManager(t, DefaultConfig())
	cancelled := make(chan error, 1)
	_ = m.Submit(context.Background(), "exe_cancel", func(ctx context.Context, lease Lease) error {
		<-ctx.Done()
		cancelled <- ctx.Err()
		return ctx.Err()
	})
	time.Sleep(50 * time.Millisecond)
	if !m.Cancel("exe_cancel") {
		t.Fatal("cancel must find the run")
	}
	select {
	case err := <-cancelled:
		if err != context.Canceled {
			t.Fatalf("job ctx err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not reach the job")
	}
}

func TestMaxConcurrentBound(t *testing.T) {
	m, _, _ := newManager(t, Config{LeaseTTL: 10 * time.Second, HeartbeatInterval: 3 * time.Second, MaxConcurrent: 1})
	release := make(chan struct{})
	_ = m.Submit(context.Background(), "exe_a", func(ctx context.Context, lease Lease) error {
		<-release
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	err := m.Submit(ctx, "exe_b", func(ctx context.Context, lease Lease) error { return nil })
	if err == nil {
		close(release)
		t.Fatal("second submit must block on capacity")
	}
	close(release)
}

func TestStopWaitsForJobs(t *testing.T) {
	m, _, _ := newManager(t, DefaultConfig())
	finished := make(chan struct{})
	_ = m.Submit(context.Background(), "exe_s", func(ctx context.Context, lease Lease) error {
		<-ctx.Done()
		close(finished)
		return nil
	})
	time.Sleep(30 * time.Millisecond)
	stopped := make(chan struct{})
	go func() { m.Stop(context.Background()); close(stopped) }()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not cancel jobs")
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not return")
	}
	if m.Submit(context.Background(), "exe_after", func(ctx context.Context, lease Lease) error { return nil }) == nil {
		t.Fatal("submit after stop must fail")
	}
}
