package builtin

import (
	"context"
	"strings"
	"testing"
)

// Claude Code 2.1.358 (live, tests/parity/told/auto-cron): CronList
// names the durable jobs first, then the session-only ones.
func TestCronListDurableFirst(t *testing.T) {
	svc := newSched(t)
	base := cronBase{svc: svc, sessionID: "ses_1"}
	for _, in := range []string{
		`{"cron":"*/5 * * * *","prompt":"first session"}`,
		`{"cron":"0 9 * * 1-5","prompt":"durable one","durable":true}`,
		`{"cron":"0 0 * * *","prompt":"second session"}`,
	} {
		if res, err := (&cronCreate{base}).Execute(context.Background(), []byte(in)); err != nil || res.IsError {
			t.Fatalf("%s: %+v %v", in, res, err)
		}
	}
	res, err := (&cronList{base}).Execute(context.Background(), []byte(`{}`))
	if err != nil || res.IsError {
		t.Fatalf("%+v %v", res, err)
	}
	lines := strings.Split(res.Output, "\n")
	if len(lines) != 3 || !strings.HasSuffix(lines[0], ": durable one") || strings.Contains(lines[0], "[session-only]") ||
		!strings.HasSuffix(lines[1], ": first session") || !strings.HasSuffix(lines[2], ": second session") {
		t.Fatalf("order:\n%s", res.Output)
	}
}

// Claude Code 2.1.358 (live, probe auto-tui-cron): CronCreate takes an
// empty prompt, and CronList shows the job with nothing after its colon.
func TestCronCreateTakesAnEmptyPrompt(t *testing.T) {
	svc := newSched(t)
	base := cronBase{svc: svc, sessionID: "ses_1"}
	for _, in := range []string{`{"cron":"* * * * *","prompt":"","recurring":false}`, `{"cron":"* * * * *","prompt":"   ","recurring":false}`} {
		res, err := (&cronCreate{base}).Execute(context.Background(), []byte(in))
		if err != nil || res.IsError || !strings.HasPrefix(res.Output, "Scheduled one-shot task ") {
			t.Fatalf("%s: %+v %v", in, res, err)
		}
	}
	res, err := (&cronList{base}).Execute(context.Background(), []byte(`{}`))
	if err != nil || res.IsError {
		t.Fatalf("%+v %v", res, err)
	}
	lines := strings.Split(res.Output, "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], " (one-shot) [session-only], next run ") || !strings.HasSuffix(lines[0], ": ") || !strings.HasSuffix(lines[1], ": ") {
		t.Fatalf("list:\n%q", res.Output)
	}
}
