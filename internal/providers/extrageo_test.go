package providers

import "testing"

// D354-135: a background session's helper requests take inference_geo
// alone out of CLAUDE_CODE_EXTRA_BODY.
func TestWithInferenceGeo(t *testing.T) {
	const body = `{"model":"m","messages":[],"stream":true}`
	for extra, want := range map[string]string{
		"":                               body,
		`{"foo":1}`:                      body,
		`{"foo":1,"inference_geo":"us"}`: `{"model":"m","messages":[],"inference_geo":"us","stream":true}`,
	} {
		got := string(WithInferenceGeo([]byte(body), func(k string) (string, bool) { return extra, k == EnvExtraBody && extra != "" }))
		if got != want {
			t.Errorf("%s: %s, want %s", extra, got, want)
		}
	}
}
