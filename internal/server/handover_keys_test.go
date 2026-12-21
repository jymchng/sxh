package server

import (
	"os"
	"strings"
	"testing"
	"time"
)

// OWN-100: the sessions' launching-shell keys reach the successor in the
// hand-over manifest (a pipe), never in its environment or arguments,
// and are handed out once.
func TestHandoverCarriesSessionKeys(t *testing.T) {
	if os.Getenv("SXH_TEST_HANDOVER_CHILD") == "1" {
		in, err := InheritFromEnv()
		if err != nil || in == nil {
			os.Exit(3)
		}
		keys := in.TakeSessionKeys()
		again := in.TakeSessionKeys()
		in.Report("keys:" + string(keys) + "|" + string(again))
		in.Close()
		os.Exit(0)
	}
	secret := `{"v":1,"sessions":{"ses-1":{"GW_KEY":{"value":"sk-test-handover-7777"}}}}`
	s, err := StartSuccessor(SuccessorSpec{
		Binary: os.Args[0], Args: []string{"-test.run=^TestHandoverCarriesSessionKeys$"},
		Env:         append(os.Environ(), "SXH_TEST_HANDOVER_CHILD=1"),
		SessionKeys: []byte(secret),
	})
	if err != nil {
		t.Fatal(err)
	}
	if env := s.cmd.Env; len(env) > 0 {
		for _, kv := range append(env, s.cmd.Args...) {
			if strings.Contains(kv, "sk-test-handover-7777") {
				t.Fatal("the keys are in the successor's environment or arguments")
			}
		}
	}
	select {
	case line := <-s.status:
		if line != "keys:"+secret+"|" {
			t.Fatalf("successor read %q", line)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no report from the successor")
	}
	<-s.exited
}
