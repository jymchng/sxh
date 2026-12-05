package client_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// A SessionStream dialing the session socket (SessionSocketDialer)
// follows its session across a daemon restart that keeps its sockets
// (handover): it reconnects to the same path with the same token,
// re-attaches and resumes, every durable event exactly once.
func TestSessionSocketStreamResumesAcrossHandover(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	ctx := context.Background()
	admin := d.Client(t)
	sess, err := admin.SessionCreateWith(ctx, client.CreateOptions{Name: "h", WorkspacePath: filepath.Join(d.Dir, "ws")})
	if err != nil {
		t.Fatal(err)
	}
	att, err := admin.SessionAttach(ctx, sess.ID, "controller")
	if err != nil {
		t.Fatal(err)
	}
	ss, ok := client.SessionSocketFrom(att)
	if !ok {
		t.Fatalf("no session socket: %v", att)
	}
	opts := client.Options{ClientID: "sdk-handover", RequestTimeout: 10 * time.Second}
	s, err := client.OpenSessionStream(ctx, nil, client.SessionStreamOptions{
		SessionID: sess.ID, Role: "controller", Reconnect: true, Dial: client.SessionSocketDialer(ss, opts),
		Backoff: client.Backoff{Initial: 10 * time.Millisecond, Max: 100 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	col := collect(s)
	submit := func(input string) []client.Envelope {
		t.Helper()
		var tr client.Turn
		if err := s.Do(ctx, "turn.submit", map[string]any{"session_id": sess.ID, "input": input}, &tr); err != nil {
			t.Fatalf("submit %s: %v", input, err)
		}
		return col.until(t, input+" completed", isType(client.EventTurnCompleted))
	}
	all := submit("first")

	d.Handover(t)
	all = append(all, col.until(t, "reconnected", isType(client.EventClientReconnected))...)
	all = append(all, submit("second")...)

	var seqs []int64
	for _, e := range all {
		if e.Sequence > 0 {
			seqs = append(seqs, e.Sequence)
		}
	}
	for i, seq := range seqs {
		if seq != int64(i+1) {
			t.Fatalf("durable sequences %v: index %d is %d", seqs, i, seq)
		}
	}
	if s.Reconnects() != 1 {
		t.Fatalf("reconnects = %d", s.Reconnects())
	}
	again, err := d.Client(t).SessionAttach(ctx, sess.ID, "controller")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := client.SessionSocketFrom(again); got != ss {
		t.Fatalf("session socket after the handover: %+v, want %+v", got, ss)
	}
}
