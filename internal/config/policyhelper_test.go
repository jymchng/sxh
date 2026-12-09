package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func osKey(t *testing.T) string {
	t.Helper()
	p := PolicyPlatforms()
	if len(p) == 0 {
		t.Skip("no policy platform key for this system")
	}
	return p[0]
}

func writeHelper(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "helper.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func doc(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Selection: the chain's helper wins over policyHelper; the chain's
// defaultSettings, then "default", serve without a helper; with neither,
// policyHelper.
func TestPlanPolicy(t *testing.T) {
	p := PlanPolicy(doc(t, `{"policyHelper":{"path":"/single"},"policyHelpers":{"wsl":{"path":"/wsl"},"linux":{"path":"/linux","outputBehavior":"merge","onFailure":"continue","defaultSettings":{"model":"x"}},"default":{"model":"d"}}}`), []string{"wsl", "linux"})
	if p.Helper == nil || p.Helper.Path != "/wsl" || p.Key != "policyHelpers.wsl" || p.PayloadKey != "policyHelpers.linux.defaultSettings" || !p.Refuse || p.Merge {
		t.Fatalf("wsl chain: %+v", p)
	}
	p = PlanPolicy(doc(t, `{"policyHelpers":{"linux":{"path":"/linux","outputBehavior":"merge","onFailure":"continue"},"default":{"model":"d","policyHelper":{"path":"/x"}}}}`), []string{"linux"})
	if p.Helper.Path != "/linux" || !p.Merge || p.Refuse || p.PayloadKey != "policyHelpers.default" {
		t.Fatalf("linux: %+v", p)
	}
	if _, ok := p.Payload["policyHelper"]; ok {
		t.Fatal("a payload configured a policy helper")
	}
	p = PlanPolicy(doc(t, `{"policyHelpers":{"macos":{"path":"/m"},"default":{"model":"d"}}}`), []string{"linux"})
	if p.Helper != nil || p.Payload["model"] != "d" {
		t.Fatalf("payload only: %+v", p)
	}
	p = PlanPolicy(doc(t, `{"policyHelper":{"path":"/single","retries":3,"onFailure":"continue"}}`), []string{"linux"})
	if p.Helper == nil || p.Key != "policyHelper" || !p.Refuse || p.Helper.Retries != 0 || len(p.Warnings) != 2 {
		t.Fatalf("singular: %+v", p)
	}
	p = PlanPolicy(doc(t, `{"policyHelpers":{"linux":{"path":"relative"}}}`), []string{"linux"})
	if !p.Empty() || len(p.Warnings) != 1 {
		t.Fatalf("relative path: %+v", p)
	}
	p = PlanPolicy(doc(t, `{"policyHelpers":{"linux":{"script":"echo","interpreter":"bash"}}}`), []string{"linux"})
	if !p.Empty() {
		t.Fatalf("bash interpreter: %+v", p)
	}
}

// The exchange: no arguments, a JSON envelope on stdout whose
// managedSettings are the settings; failures name their cause.
func TestRunPolicyHelper(t *testing.T) {
	ctx := context.Background()
	h := writeHelper(t, `[ $# -eq 0 ] || exit 9; [ "$PATH" = /usr/bin:/bin:/usr/sbin:/sbin ] || exit 8; [ -z "$LD_PRELOAD" ] || exit 7; [ "$(pwd)" = / ] || exit 6; echo '{"managedSettings":{"model":"m","policyHelpers":{}},"version":1}'`)
	t.Setenv("LD_PRELOAD", "/nonexistent.so")
	out, err := RunPolicyHelper(ctx, "k", PolicyHelperEntry{Path: h})
	if err != nil || out["model"] != "m" {
		t.Fatalf("run: %v %v", out, err)
	}
	if _, ok := out["policyHelpers"]; ok {
		t.Fatal("the output configured further policy helpers")
	}
	out, err = RunPolicyHelper(ctx, "k", PolicyHelperEntry{Script: `echo '{"managedSettings":{"model":"s"}}'`, Interpreter: "sh"})
	if err != nil || out["model"] != "s" {
		t.Fatalf("inline script: %v %v", out, err)
	}
	for body, want := range map[string]string{
		`echo not json`:                         "invalid envelope: stdout is not a JSON object",
		`echo '{"other":1}'`:                    `invalid envelope: no "managedSettings" object`,
		`echo boom >&2; exit 3`:                 "exited with code 3; policyHelper stderr: boom",
		`head -c 2000000 /dev/zero | tr '\0' a`: "subprocess stdout exceeded",
	} {
		if _, err := RunPolicyHelper(ctx, "k", PolicyHelperEntry{Path: writeHelper(t, body)}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
	start := time.Now()
	if _, err := RunPolicyHelper(ctx, "k", PolicyHelperEntry{Path: writeHelper(t, "sleep 5"), TimeoutMs: 1000}); err == nil || !strings.Contains(err.Error(), "timed out after 1000 ms") {
		t.Errorf("timeout: %v", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("the timeout took %v", time.Since(start))
	}
	if _, err := RunPolicyHelper(ctx, "k", PolicyHelperEntry{Path: "/nonexistent/helper"}); err == nil || !strings.Contains(err.Error(), "cannot stat path") {
		t.Errorf("missing: %v", err)
	}
}

// Retries re-run a helper that failed to execute, not one whose output
// was refused.
func TestPolicyHelperRetries(t *testing.T) {
	count := filepath.Join(t.TempDir(), "count")
	h := writeHelper(t, `echo x >> '`+count+`'; [ "$(wc -l < '`+count+`')" -ge 3 ] || exit 1; echo '{"managedSettings":{"model":"r"}}'`)
	out, err := runWithRetries(context.Background(), "k", PolicyHelperEntry{Path: h, Retries: 2})
	if err != nil || out["model"] != "r" {
		t.Fatalf("retries: %v %v", out, err)
	}
	count2 := filepath.Join(t.TempDir(), "count")
	bad := writeHelper(t, `echo x >> '`+count2+`'; echo nope`)
	if _, err := runWithRetries(context.Background(), "k", PolicyHelperEntry{Path: bad, Retries: 3}); err == nil {
		t.Fatal("refused output was accepted")
	}
	if b, _ := os.ReadFile(count2); strings.Count(string(b), "x") != 1 {
		t.Fatalf("refused output was retried: %q", b)
	}
}

func managedFile(t *testing.T, content string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvManagedFile, p)
	t.Setenv(EnvUserFile, "")
	ResetPolicyForTest()
	t.Cleanup(ResetPolicyForTest)
}

func managedDocs(t *testing.T) []map[string]any {
	t.Helper()
	srcs, err := RuntimeSources("")
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, s := range srcs {
		if s.Label == SourceManaged {
			var m map[string]any
			_ = json.Unmarshal(s.Doc, &m)
			m["@path"] = s.Path
			out = append(out, m)
		}
	}
	return out
}

// The daemon's managed sources: the helper's output replaces the
// managed file, or merges over it.
func TestRuntimeSourcesPolicyHelper(t *testing.T) {
	key := osKey(t)
	h := writeHelper(t, `echo '{"managedSettings":{"cleanupPeriodDays":7}}'`)
	managedFile(t, `{"cleanupPeriodDays":30,"includeCoAuthoredBy":false,"policyHelpers":{"`+key+`":{"path":"`+h+`"}}}`)
	docs := managedDocs(t)
	if len(docs) != 1 || docs[0]["@path"] != PolicyHelperPath || docs[0]["cleanupPeriodDays"] != float64(7) || docs[0]["includeCoAuthoredBy"] != nil {
		t.Fatalf("replace: %v", docs)
	}
	managedFile(t, `{"cleanupPeriodDays":30,"includeCoAuthoredBy":false,"policyHelpers":{"`+key+`":{"path":"`+h+`","outputBehavior":"merge"}}}`)
	if docs := managedDocs(t); len(docs) != 2 || docs[1]["@path"] != PolicyHelperPath {
		t.Fatalf("merge: %v", docs)
	}
}

// onFailure: "refuse" (the default) stops the daemon; a static payload
// serves in the helper's place; "continue" starts on the managed file.
func TestRuntimeSourcesPolicyHelperFailure(t *testing.T) {
	key := osKey(t)
	bad := writeHelper(t, `exit 4`)
	managedFile(t, `{"policyHelpers":{"`+key+`":{"path":"`+bad+`"}}}`)
	if _, err := RuntimeSources(""); err == nil || !strings.Contains(err.Error(), "sxh cannot start") || !strings.Contains(err.Error(), "exited with code 4") {
		t.Fatalf("refuse: %v", err)
	}
	managedFile(t, `{"policyHelpers":{"`+key+`":{"path":"`+bad+`","defaultSettings":{"cleanupPeriodDays":3}}}}`)
	if docs := managedDocs(t); len(docs) != 1 || docs[0]["@path"] != "policyHelpers."+key+".defaultSettings" || docs[0]["cleanupPeriodDays"] != float64(3) {
		t.Fatalf("payload: %v", docs)
	}
	if n := CurrentPolicy().Notice; !strings.Contains(n, "static settings payload") {
		t.Fatalf("notice: %q", n)
	}
	managedFile(t, `{"cleanupPeriodDays":9,"policyHelpers":{"`+key+`":{"path":"`+bad+`","onFailure":"continue"}}}`)
	if docs := managedDocs(t); len(docs) != 1 || docs[0]["cleanupPeriodDays"] != float64(9) {
		t.Fatalf("continue: %v", docs)
	}
	if n := CurrentPolicy().Notice; !strings.Contains(n, `onFailure "continue"`) {
		t.Fatalf("notice: %q", n)
	}
}

// refreshIntervalMs re-runs the helper; a failed refresh keeps the last
// good output.
func TestPolicyHelperRefresh(t *testing.T) {
	key := osKey(t)
	state := filepath.Join(t.TempDir(), "value")
	if err := os.WriteFile(state, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := writeHelper(t, `v=$(cat '`+state+`'); [ "$v" = fail ] && exit 1; echo "{\"managedSettings\":{\"cleanupPeriodDays\":$v}}"`)
	managedFile(t, `{"policyHelpers":{"`+key+`":{"path":"`+h+`","refreshIntervalMs":1000}}}`)
	first := ManagedPolicy(doc(t, `{"policyHelpers":{"`+key+`":{"path":"`+h+`","refreshIntervalMs":1000}}}`))
	if first.Settings["cleanupPeriodDays"] != float64(1) {
		t.Fatalf("first: %+v", first)
	}
	if err := os.WriteFile(state, []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return PolicyGeneration() != first.Generation })
	if got := CurrentPolicy().Settings["cleanupPeriodDays"]; got != float64(2) {
		t.Fatalf("refreshed: %v", got)
	}
	if err := os.WriteFile(state, []byte("fail"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(CurrentPolicy().Notice, "retaining current policy") })
	if got := CurrentPolicy().Settings["cleanupPeriodDays"]; got != float64(2) {
		t.Fatalf("after a failed refresh: %v", got)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
