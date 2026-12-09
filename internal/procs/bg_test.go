package procs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// BG-08: idle reaping is off by default; with processes.idle_reap_after
// a quiet process is stopped, its record says why, a notice is held, and
// a process that keeps writing or that a monitor watches is left alone.
func TestIdleReapStopsQuietProcesses(t *testing.T) {
	off := newHarness(t, nil)
	p0 := off.start("sleep 30", nil)
	if n := off.m.ReapIdle(time.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("reaping is off by default, reaped %d", n)
	}
	_, _ = off.m.Stop(context.Background(), p0.ID, "KILL", "")

	// The reaper's own tick does the work (period: a quarter of the idle
	// time).
	h := newHarness(t, func(c *Config) { c.IdleReapAfter = 3 * time.Second })
	chatty := h.start("while true; do echo tick; sleep 0.1; done", nil)
	watched := h.start("sleep 30", nil)
	h.monitor(MonitorSpec{ProcessID: watched.ID, Description: "watch", Deadline: time.Minute})
	quiet := h.start("sleep 30", func(s *StartSpec) { s.Name = "quiet one" })
	rec := h.waitStatus(quiet.ID, StatusKilled)
	if !strings.HasPrefix(rec.Detail, ReapedDetailPrefix+"3s") {
		t.Fatalf("detail of a reaped process: %q", rec.Detail)
	}
	for _, id := range []string{chatty.ID, watched.ID} {
		if r, _ := h.m.Get(context.Background(), id); r.Status != StatusRunning {
			t.Fatalf("%s was reaped: %+v", id, r)
		}
	}
	eventually(t, "the held notice", func() bool {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		return len(h.store.held["ses_1"]) > 0
	})
	held, _ := h.store.TakeNotices(context.Background(), "ses_1")
	if len(held) != 1 || !strings.HasPrefix(held[0], NoticeReaped+": ") || !strings.Contains(held[0], `"quiet one"`) || !strings.Contains(held[0], "idle reaping") {
		t.Fatalf("held notices: %q", held)
	}
	eventually(t, "the reaped process.exited event", func() bool {
		ev := h.store.eventsOf(EventProcessExited)
		return len(ev) > 0 && strings.HasPrefix(ev[len(ev)-1].Payload["detail"].(string), ReapedDetailPrefix)
	})
	exited := h.store.eventsOf(EventProcessExited)
	if len(exited) == 0 || !strings.HasPrefix(exited[len(exited)-1].Payload["detail"].(string), ReapedDetailPrefix) {
		t.Fatalf("process.exited: %v", exited)
	}
}

// BG-08: a process whose output passed the log cap says so in its record
// and its process.exited event. Its exit notice is Claude Code's
// <task-notification>, which quotes no output and names the log file.
func TestLogCapIsReported(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.LogCapBytes = 4096 })
	p := h.start("i=0; while [ $i -lt 400 ]; do echo line-$i-xxxxxxxxxxxxxxxxxxxxxxxx; i=$((i+1)); done", func(s *StartSpec) { s.NotifyOnExit = true })
	rec := h.waitStatus(p.ID, StatusExited)
	if !rec.LogTruncated {
		t.Fatalf("record: %+v", rec)
	}
	// Get reports the exit from the live record at once; the event is
	// stored right after, so wait for it.
	eventually(t, "the process.exited event", func() bool { return len(h.store.eventsOf(EventProcessExited)) > 0 })
	ev := h.store.eventsOf(EventProcessExited)
	if len(ev) != 1 || ev[0].Payload["log_truncated"] != true {
		t.Fatalf("process.exited: %v", ev)
	}
	eventually(t, "the exit notice", func() bool { return len(h.delivered()) == 1 })
	if in := h.delivered()[0].input; !strings.HasPrefix(in, "<task-notification>") || !strings.Contains(in, "<output-file>"+rec.LogPath+"</output-file>") {
		t.Fatalf("exit notice:\n%s", in)
	}
}

func TestDeniedAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "10.1.2.3": true, "192.168.1.1": true, "172.16.0.1": true, "169.254.169.254": true,
		"::1": true, "fe80::1": true, "fd00::1": true, "0.0.0.0": true, "100.64.0.1": true, "224.0.0.1": true,
		"::ffff:127.0.0.1": true, "93.184.216.34": false, "2606:4700::1111": false,
	} {
		if got := deniedAddr(netip.MustParseAddr(addr)) != ""; got != want {
			t.Errorf("deniedAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

// BG-19: a WebSocket monitor turns text frames into events, reports
// binary frames as a placeholder, and ends with the socket.
func TestWSMonitorFramesBecomeEvents(t *testing.T) {
	up := websocket.Upgrader{}
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte("deploy started"))
		_ = c.WriteMessage(websocket.BinaryMessage, []byte{1, 2, 3})
		_ = c.WriteMessage(websocket.TextMessage, []byte("step 1\nstep 2"))
		<-release
		_ = c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"))
		_, _, _ = c.ReadMessage()
	}))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	// Private addresses are refused unless allowed.
	denied := newHarness(t, nil)
	if _, err := denied.m.StartMonitor(context.Background(), MonitorSpec{SessionID: "ses_1", Description: "events", Cwd: denied.dir, WS: &WSSource{URL: url}}); err == nil || !strings.Contains(err.Error(), "private, link-local, or cloud-metadata range") {
		t.Fatalf("loopback WebSocket: %v", err)
	}
	for _, bad := range []string{"http://example.com/", "ws://user:pw@example.com/", "ws://example.com/a b"} {
		if _, err := denied.m.StartMonitor(context.Background(), MonitorSpec{SessionID: "ses_1", Description: "x", Cwd: denied.dir, WS: &WSSource{URL: bad}}); err == nil || !strings.Contains(err.Error(), "ws:// or wss://") {
			t.Fatalf("%s: %v", bad, err)
		}
	}

	h := newHarness(t, func(c *Config) { c.WSAllowPrivate = true; c.MonitorWindow = 300 * time.Millisecond })
	mon := h.monitor(MonitorSpec{Description: "deploy events", Cwd: h.dir, WS: &WSSource{URL: url}})
	if mon.Command != "websocket "+url || mon.ProcessID == "" {
		t.Fatalf("monitor record: %+v", mon)
	}
	eventually(t, "the first event", func() bool { return len(h.delivered()) >= 1 })
	in := h.delivered()[0].input
	for _, want := range []string{"deploy started", "[binary frame, 3 bytes]", "step 1\nstep 2"} {
		if !strings.Contains(in, want) {
			t.Fatalf("event input misses %q:\n%s", want, in)
		}
	}
	close(release)
	done := h.waitMonitor(mon.ID, MonitorEnded)
	if done.EndReason != ReasonStreamEnded || !strings.Contains(done.EndDetail, "WebSocket closed: 1000") {
		t.Fatalf("ended monitor: %+v", done)
	}
	p := h.waitStatus(mon.ProcessID, StatusExited)
	if p.PID != 0 || p.ExitCode == nil || *p.ExitCode != 0 {
		t.Fatalf("socket process record: %+v", p)
	}
}

// BG-19: stopping a WebSocket monitor closes the socket and records the
// stop; nothing signals a process group.
func TestWSMonitorStop(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	h := newHarness(t, func(c *Config) { c.WSAllowPrivate = true })
	mon := h.monitor(MonitorSpec{Description: "quiet socket", Cwd: h.dir, WS: &WSSource{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}})
	if _, err := h.m.StopMonitorByUser(context.Background(), mon.ID); err != nil {
		t.Fatal(err)
	}
	h.waitMonitor(mon.ID, MonitorStopped)
	if p := h.waitStatus(mon.ProcessID, StatusKilled); p.Detail == "" {
		t.Fatalf("socket process after stop: %+v", p)
	}
}
