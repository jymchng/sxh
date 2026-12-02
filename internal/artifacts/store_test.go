package artifacts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

func newStore(t *testing.T, maxBytes int64) (*Store, *sqlite.Repos, string) {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	// Unique per test: a constant name would share one database across tests.
	dsn := fmt.Sprintf("file:sxh_art_%s?mode=memory&cache=shared", hex.EncodeToString(b[:]))
	db, err := sqlite.Open(context.Background(), dsn, time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)
	dir := filepath.Join(t.TempDir(), "artifacts")
	st, err := New(dir, repos, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return st, repos, dir
}

func TestPutReadRoundTrip(t *testing.T) {
	st, _, _ := newStore(t, 1<<20)
	ctx := context.Background()
	payload := bytes.Repeat([]byte("large tool output;"), 1000)
	ref, err := st.Put(ctx, "ses_rt", payload, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	got, rref, err := st.ReadAll(ctx, ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) || rref.ID != ref.ID || rref.Size != int64(len(payload)) {
		t.Fatal("round trip mismatch")
	}
	if len(ref.SHA256) != 64 {
		t.Fatalf("sha length = %d", len(ref.SHA256))
	}
	if ref.Path == "" {
		t.Fatal("internal path missing for store-local use")
	}
}

func TestPutDeduplicatesByHash(t *testing.T) {
	st, _, _ := newStore(t, 1<<20)
	ctx := context.Background()
	r1, err := st.Put(ctx, "ses_a", []byte("same content"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := st.Put(ctx, "ses_a", []byte("same content"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if r1.ID != r2.ID || r1.SHA256 != r2.SHA256 {
		t.Fatalf("dedupe broken: %+v %+v", r1, r2)
	}
	data, ref, err := st.ReadAll(ctx, r1.ID)
	if err != nil || string(data) != "same content" || ref.SHA256 != r1.SHA256 {
		t.Fatalf("read: %v %s", err, data)
	}
	if err := st.Verify(ctx, r1.ID); err != nil {
		t.Fatalf("verify: %v", err)
	}
	// Ref marshal exposes no filesystem path.
	if bytes.Contains(r1.Marshal(), []byte("artifacts")) {
		t.Fatal("ref must not leak paths")
	}
	_ = io.Discard
	_ = os.Getpid
}

func TestIntegrityCheck(t *testing.T) {
	st, _, dir := newStore(t, 1<<20)
	ctx := context.Background()
	ref, err := st.Put(ctx, "ses_a", []byte("tamper me"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Verify(ctx, ref.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ref.Path, []byte("tampered!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.Verify(ctx, ref.ID); err == nil {
		t.Fatal("tampered artifact must fail verification")
	}
	_ = dir
}

func TestSizeCapAndErrors(t *testing.T) {
	st, _, _ := newStore(t, 16)
	_, err := st.Put(context.Background(), "ses_a", make([]byte, 32), "application/octet-stream")
	if err == nil {
		t.Fatal("oversized payload must be rejected")
	}
	if _, _, err := st.ReadAll(context.Background(), "art_missing000000000000000"); err == nil {
		t.Fatal("missing artifact must 404")
	}
}
