package agent

import "testing"

func TestLoneSurrogates(t *testing.T) {
	for in, want := range map[string]string{
		`{"content":"\ud83d\ude00 \ud83d\n"}`: `{"content":"\ud83d\ude00 \ufffd\n"}`,
		`{"content":"\ude00x\uD83D"}`:         `{"content":"\ufffdx\ufffd"}`,
		`{"content":"a\\ud83d \u00e9 \\\\"}`:  `{"content":"a\\ud83d \u00e9 \\\\"}`,
		`{"content":"\ud83d\ud83d\ude00"}`:    `{"content":"\ufffd\ud83d\ude00"}`,
		`{"command":"echo hi"}`:               `{"command":"echo hi"}`,
	} {
		if got := string(loneSurrogates([]byte(in))); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}
