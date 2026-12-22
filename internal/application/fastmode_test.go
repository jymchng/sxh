package application

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// fastSvc is modelsSvc with the user's settings file written.
func fastSvc(t *testing.T, user string) *Services {
	t.Helper()
	file := filepath.Join(t.TempDir(), settings.ProjectFile)
	t.Setenv(settings.EnvUserFile, file)
	if err := os.WriteFile(file, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	return modelsSvc(t)
}

// OWN-106: which model a session with fastMode saved starts on, and
// whether it is fast, as Claude Code 2.1.354 (capture
// cc-2.1.354/fast-mode).
func TestFastModeModelAtTheStart(t *testing.T) {
	for _, c := range []struct {
		name, user, flag, model string
		env                     [2]string
		want                    string
		fast                    bool
	}{
		{name: "no model", user: `{"fastMode": true}`, want: "claude-opus-5-5", fast: true},
		{name: "saved opus", user: `{"fastMode": true, "model": "opus"}`, want: "claude-opus-5-5", fast: true},
		{name: "saved opus[1m]", user: `{"fastMode": true, "model": "opus[1m]"}`, want: "claude-opus-5-5", fast: true},
		{name: "saved best", user: `{"fastMode": true, "model": "best"}`, want: "claude-opus-5-6"},
		{name: "saved id", user: `{"fastMode": true, "model": "claude-opus-5-6"}`, want: "claude-opus-5-6"},
		{name: "saved sonnet", user: `{"fastMode": true, "model": "sonnet"}`, want: "claude-sonnet-5-6"},
		{name: "saved opus 5", user: `{"fastMode": true, "model": "claude-opus-5"}`, want: "claude-opus-5", fast: true},
		{name: "saved fable", user: `{"fastMode": true, "model": "fable"}`, want: "claude-fable-5-2"},
		{name: "opus of --settings", user: `{"fastMode": true}`, flag: `{"model": "opus"}`, want: "claude-opus-5-6"},
		{name: "--model opus", user: `{"fastMode": true}`, model: "opus", want: "claude-opus-5-6"},
		{name: "ANTHROPIC_MODEL", user: `{"fastMode": true}`, env: [2]string{"ANTHROPIC_MODEL", "opus"}, want: "claude-opus-5-6"},
		{name: "pinned", user: `{"fastMode": true}`, env: [2]string{"ANTHROPIC_DEFAULT_OPUS_MODEL", "claude-opus-5-6"}, want: "claude-opus-5-6"},
		{name: "not listed", user: `{"fastMode": true}`, flag: avail("claude-opus-5-6"), want: "claude-opus-5-6"},
		{name: "off", user: `{"fastMode": false}`, want: "claude-opus-5-6"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := fastSvc(t, c.user)
			if c.env[0] != "" {
				t.Setenv(c.env[0], c.env[1])
			}
			sess := modelsSession(t, s, c.flag, "", "", c.model)
			prov, model := s.ModelSelection(sess)
			model = s.canonicalModel(t.Context(), prov, model)
			if model != c.want && model != c.want+"[1m]" || s.FastModeActive(t.Context(), sess, prov, model) != c.fast {
				t.Errorf("%s fast %v, want %s %v", model, s.FastModeActive(t.Context(), sess, prov, model), c.want, c.fast)
			}
			if s.FastModeStartsOn(sess) != (c.want == providers.FastModeModel) {
				t.Errorf("FastModeStartsOn = %v", s.FastModeStartsOn(sess))
			}
		})
	}
}

// Fable 5.2 is fast only once /fast asked for it, for that model; a
// print-mode session takes fastMode from --settings, not from the
// user's file.
func TestFastModeScopes(t *testing.T) {
	s := fastSvc(t, `{"fastMode": true}`)
	sess := modelsSession(t, s, "", "", "", "claude-fable-5-2")
	active := func(model string) bool { return s.FastModeActive(t.Context(), sess, "anthropic", model) }
	sess.Config[ConfigFastMode] = "true"
	if active("claude-fable-5-2") {
		t.Error("fable is fast without /fast")
	}
	sess.Config[ConfigFastModeModel] = "claude-fable-5-2"
	if !active("claude-fable-5-2") || active("claude-mythos-5-2") {
		t.Error("/fast on fable does not make fable alone fast")
	}
	for flag, want := range map[string]bool{"": false, `{"fastMode": true}`: true} {
		sess := modelsSession(t, s, flag, "", "", "")
		sess.Config[ConfigEntrypoint] = EntrypointHeadless
		if got := s.FastModeOn(t.Context(), sess); got != want {
			t.Errorf("-p with --settings %q: fast mode %v, want %v", flag, got, want)
		}
	}
}
