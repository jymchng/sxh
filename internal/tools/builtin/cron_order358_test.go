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

// Claude Code 2.1.358 (live, probe auto-cron-more): the answer for a new
// one-shot task names the session-only one-shot tasks that wait, with
// their schedules as a one-shot's are worded and the first 200
// characters of their prompts; a recurring job's answer names none, and
// a durable task is not named.
func TestCronCreateNamesWaitingOneShots(t *testing.T) {
	svc := newSched(t)
	base := cronBase{svc: svc, sessionID: "ses_1"}
	create := func(in string) string {
		t.Helper()
		res, err := (&cronCreate{base}).Execute(context.Background(), []byte(in))
		if err != nil || res.IsError {
			t.Fatalf("%s: %+v %v", in, res, err)
		}
		return res.Output
	}
	id := func(out string) string { return strings.Fields(out)[3] }
	const tail = "\nIf the new task or a newer instruction makes one of these out of date, cancel it with CronDelete. Keep reminders that a person asked for, and checks on other work."
	if out := create(`{"cron":"* * * * *","prompt":"every"}`); !strings.HasPrefix(out, "Scheduled recurring job ") || !strings.Contains(out, " (Every minute). ") {
		t.Fatal(out)
	}
	a := create(`{"cron":"*/5 * * * *","prompt":"zcm a","recurring":false}`)
	if !strings.Contains(a, " (*/5 * * * *). ") || strings.Contains(a, "Other session-only") {
		t.Fatalf("first one-shot: %s", a)
	}
	long := "zcm b " + strings.Repeat("long ", 50)
	b := create(`{"cron":"0 9 * * *","prompt":"` + long + `\nsecond line","recurring":false}`)
	if want := "\nOther session-only one-shot tasks that have yet to fire:\n" + id(a) + " — */5 * * * *: zcm a" + tail; !strings.Contains(b, " (Once at 9:00 AM). ") || !strings.HasSuffix(b, want) {
		t.Fatalf("second one-shot: %s", b)
	}
	if out := create(`{"cron":"*/7 * * * *","prompt":"rec"}`); strings.Contains(out, "Other session-only") {
		t.Fatalf("a recurring job names them: %s", out)
	}
	d := create(`{"cron":"0 10 * * *","prompt":"durable once","recurring":false,"durable":true}`)
	listed := "\nOther session-only one-shot tasks that have yet to fire:\n" + id(a) + " — */5 * * * *: zcm a\n" + id(b) + " — Once at 9:00 AM: " + long[:200] + tail
	if !strings.HasSuffix(d, listed) {
		t.Fatalf("durable one-shot: %s", d)
	}
	c := create(`{"cron":"0 11 * * 1-5","prompt":"zcm c","recurring":false}`)
	if !strings.Contains(c, " (0 11 * * 1-5). ") || !strings.HasSuffix(c, listed) {
		t.Fatalf("the durable task is named, or the list differs: %s", c)
	}
	res, err := (&cronList{base}).Execute(context.Background(), []byte(`{}`))
	if err != nil || !strings.Contains(res.Output, id(d)+" — Once at 10:00 AM (one-shot), next run ") || !strings.Contains(res.Output, id(a)+" — */5 * * * * (one-shot) [session-only], next run ") {
		t.Fatalf("list: %+v %v", res, err)
	}
}
