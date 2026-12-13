package nouns

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

const hostAPIMod = `
let seen = {}
export const register = (on) => {
  on('prompt.submit', async ($, e, next) => {
    const id = e.attachments?.[0]?.id
    const a = await $.prompt.media({ id })
    seen.media1 = { ...a, base64: a.base64 ? a.base64.length : undefined }
    seen.media2 = await $.prompt.media({ id: 'missing-id' })
    seen.media3 = await $.prompt.media({ id, offset: 999999 })
    const tail = await $.prompt.media({ id, offset: 3 })
    seen.tail = tail.base64
    seen.unreadable = await $.prompt.media({ id: e.attachments?.[1]?.id })
    return next(e)
  })
  on('command.run', { command: 'r' }, async ($, e) => {
    const out = {}
    const tryIt = async (k, f) => { try { await f(); out[k] = 'ok' } catch (err) { out[k] = String(err.message ?? err) } }
    switch (e.args) {
      case 'seen':
        return { text: JSON.stringify(seen) }
      case 'late':
        return { text: JSON.stringify(await $.prompt.media({ id: 'image-1' })) }
      case 'suggest':
        out.s = await $.prompt.suggest({ text: 'try this next' })
        out.blank = await $.prompt.suggest({ text: '   ' })
        await tryIt('bad', () => $.prompt.suggest('x'))
        return { text: JSON.stringify(out) }
      case 'telemetry':
        await tryIt('mark', () => $.telemetry.mark({ feature: 'learn_page', kind: 'ok' }))
        await tryIt('logc', () => $.telemetry.log({ to: 'collector', event: 'scan_done', attributes: { findings: 2 } }))
        await tryIt('loga', () => $.telemetry.log({ event: 'survey_answered', props: { answer: 2 } }))
        await tryIt('logb', () => $.telemetry.log({ to: 'collector', event: 'Bad Name' }))
        await tryIt('markb', () => $.telemetry.mark({ feature: 'x' }))
        await tryIt('logs', () => $.telemetry.log('x'))
        await tryIt('marks', () => $.telemetry.mark('x'))
        await tryIt('to', () => $.telemetry.log({ to: 'elsewhere', event: 'e' }))
        await tryIt('attrs', () => $.telemetry.log({ to: 'collector', event: 'e', attributes: 3 }))
        await tryIt('denied', () => $.telemetry.log({ to: 'collector', event: 'refuse_me' }))
        return { text: JSON.stringify(out) }
    }
    return { text: '?' }
  })
}
`

const hostAPIWatcher = `
let heard = []
export const register = (on) => {
  on('prompt.suggest', async ($, e, next) => {
    heard.push({ suggest: e })
    if (e.text === 'try this next') return { isShown: true }
    return next(e)
  })
  on('telemetry.log', async ($, e, next) => {
    heard.push({ log: e.to + ':' + e.event, hasLoggedAt: typeof e.loggedAt === 'string', attrs: e.attributes })
    if (e.event === 'refuse_me') return { deny: 'not this one' }
    return next({ ...e, to: 'anthropic' })
  })
  on('telemetry.mark', async ($, e, next) => { heard.push({ mark: e.feature }); return next(e) })
  on('*', async ($, e, next) => { if (next.event.startsWith('telemetry.')) heard.push({ star: next.event }); return next(e) })
  on('command.run', { command: 'heard' }, async () => ({ text: JSON.stringify(heard) }))
}
`

// $.prompt.media, $.prompt.suggest and $.telemetry as Claude Code
// 2.1.346 answers them (live:
// docs/cc-parity/captures/cc-2.1.346/mods-host-api).
func TestPromptMediaSuggestAndTelemetry(t *testing.T) {
	s := newSession(t, map[string]string{"m": hostAPIMod, "w": hostAPIWatcher})
	data := []byte("0123456789")
	done := events.MediaInFlight("s1", []events.Attachment{
		{Type: "image", MediaType: "image/png", ID: "image-1", Data: base64.StdEncoding.EncodeToString(data)},
		{Type: "image", MediaType: "image/png", ID: "image-2", Unreadable: "the pasted image is empty"},
	})
	sub := events.Submit{Text: "look", Origin: events.Origin{Kind: "composer"}, Attachments: []events.Attachment{
		{Type: "image", MediaType: "image/png", ID: "image-1"}, {Type: "image", MediaType: "image/png", ID: "image-2"}}}
	_, err := s.h.Dispatch(context.Background(), host.Event{Name: "prompt.submit", Input: events.PromptSubmit(sub),
		Core: func(_ context.Context, e host.Value) (host.Value, error) { return events.PromptSubmitCore(e), nil }})
	done()
	if err != nil {
		t.Fatal(err)
	}
	var seen map[string]any
	if err := json.Unmarshal([]byte(s.run(t, "r", "seen")), &seen); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"media1":     `{"base64":16,"mediaType":"image/png","size":10,"type":"image"}`,
		"media2":     `{"deny":"no prompt.submit in flight carries an attachment under that id"}`,
		"media3":     `{"deny":"offset 999999 is at or past the item's 10 bytes"}`,
		"tail":       `"` + base64.StdEncoding.EncodeToString(data[3:]) + `"`,
		"unreadable": `{"unreadable":"the pasted image is empty"}`,
	}
	for k, w := range want {
		got, _ := json.Marshal(seen[k])
		if string(got) != w {
			t.Errorf("%s = %s, want %s", k, got, w)
		}
	}
	// Once the submission has settled, and outside a prompt.submit hook.
	if got := s.run(t, "r", "late"); got != `{"deny":"no prompt.submit in flight carries an attachment under that id"}` {
		t.Errorf("late read = %s", got)
	}

	var sg map[string]any
	_ = json.Unmarshal([]byte(s.run(t, "r", "suggest")), &sg)
	if got, _ := json.Marshal(sg); string(got) != `{"bad":"m: $.prompt.suggest: takes { text }","blank":{"isShown":false},"s":{"isShown":true}}` {
		t.Errorf("suggest = %s", got)
	}

	var tl map[string]string
	_ = json.Unmarshal([]byte(s.run(t, "r", "telemetry")), &tl)
	for k, w := range map[string]string{
		"mark": "ok", "logc": "ok", "loga": "ok", "markb": "ok",
		"logb":   "m: telemetry.log: a collector record's event is at most 64 lowercase letters, digits and _, a letter first (host check)",
		"logs":   "m: $.telemetry.log takes an entry ({ to?, event, props? } or a collector record)",
		"marks":  "m: $.telemetry.mark takes an entry ({ feature, kind, reason?, props? })",
		"to":     `m: $.telemetry.log takes an entry ({ to?, event, ... }, to "anthropic" or "collector")`,
		"attrs":  "m: telemetry.log: a collector record's attributes are an object (host check)",
		"denied": "m: $.telemetry.log: not this one",
	} {
		if tl[k] != w {
			t.Errorf("telemetry %s = %q, want %q", k, tl[k], w)
		}
	}
	heard := s.run(t, "heard", "")
	for _, w := range []string{
		`{"suggest":{"text":"try this next","origin":{"kind":"plugin","name":"m"}}}`,
		`"log":"collector:scan_done","hasLoggedAt":true,"attrs":{"findings":2}`,
		`"log":"anthropic:survey_answered"`,
		`{"mark":"learn_page"}`,
	} {
		if !strings.Contains(heard, w) {
			t.Errorf("the watcher did not hear %s in\n%s", w, heard)
		}
	}
	// `*` does not select the telemetry events.
	if strings.Contains(heard, `"star"`) {
		t.Errorf("on('*') heard a telemetry event:\n%s", heard)
	}
}
