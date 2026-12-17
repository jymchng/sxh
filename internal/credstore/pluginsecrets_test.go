package credstore

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Plugin secrets (sensitive plugin options) are one item of the
// platform's backend, "sxh-plugin-secrets", and the "pluginSecrets"
// member of credentials.json in the file, beside the API keys, as
// Claude Code's .credentials.json keeps them (capture
// cc-2.1.351/r2-plugopts/install-optp.txt).
func TestPluginSecrets(t *testing.T) {
	isolate(t)
	ctx := context.Background()
	all := map[string]map[string]string{"optp@optm": {"api_token": "sekret1"}, "mbp@optm/bunsrv": {"secret": "s3"}}

	file := &Store{Primary: NewFile(FilePath()), Meta: NewMeta(MetaPath())}
	if _, _, err := file.Set(ctx, "p", fakeKey, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := file.SetPluginSecrets(ctx, all); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(FilePath())
	var doc map[string]json.RawMessage
	if json.Unmarshal(b, &doc) != nil || string(doc["pluginSecrets"]) == "" || string(doc["apiKeys"]) == "" {
		t.Fatalf("file %s", b)
	}
	if got, err := file.PluginSecrets(ctx); err != nil || !reflect.DeepEqual(got, all) {
		t.Fatalf("got %v %v", got, err)
	}
	if k, _, _ := file.Get(ctx, "p"); k != fakeKey {
		t.Fatal("the API key was lost")
	}
	if _, err := file.SetPluginSecrets(ctx, map[string]map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := file.PluginSecrets(ctx); len(got) != 0 {
		t.Fatalf("left %v", got)
	}

	f := newFake()
	kc := &Store{Primary: NewKeychain(f.run), File: NewFile(FilePath()), Meta: NewMeta(MetaPath())}
	if _, err := kc.SetPluginSecrets(ctx, all); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.items["sxh-plugin-secrets"]; !ok {
		t.Fatalf("items %v", f.items)
	}
	for _, c := range f.calls {
		for _, a := range c.args {
			if a == "sekret1" {
				t.Fatal("a secret on a command line")
			}
		}
	}
	if got, err := kc.PluginSecrets(ctx); err != nil || !reflect.DeepEqual(got, all) {
		t.Fatalf("got %v %v", got, err)
	}
}
