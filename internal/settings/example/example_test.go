package example

import (
	"bytes"
	"os"
	"testing"
)

// CFG-20: the example in the binary is docs/settings.example.jsonc,
// byte for byte.
func TestEmbeddedCopyIsTheCanonicalFile(t *testing.T) {
	want, err := os.ReadFile("../../../docs/settings.example.jsonc")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, JSONC) {
		t.Fatal("internal/settings/example/settings.example.jsonc differs from docs/settings.example.jsonc: cp docs/settings.example.jsonc internal/settings/example/")
	}
	if !bytes.Contains(JSONC, []byte("sxh never reads this file")) {
		t.Fatal("the example's header must say that sxh never reads it")
	}
}
