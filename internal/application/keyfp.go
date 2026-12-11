package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// ConfigAPIKeyFingerprint is the fingerprint of the API key a session
// began with (owner decision 2026-12-10, after Claude Code 2.1.341's
// account check): print mode refuses to resume the session with another
// key unless --allow-account-switch is given. It is recorded by the
// session's first turn; a client clears it (the only value it may set)
// to let the next turn record the current key.
const ConfigAPIKeyFingerprint = "api_key_fp"

// KeyFingerprint is a short salted hash of the API key the session's
// provider sends now: the first 12 hex digits of SHA-256 over a fixed
// tag, the session ID (the salt) and the key. The key itself is never
// stored or returned. "" when the provider's key comes from neither an
// environment variable nor the store (an apiKeyHelper, a header, none).
func (s *Services) KeyFingerprint(ctx context.Context, sess *session.Session) string {
	if sess == nil || s.cfg == nil {
		return ""
	}
	provName, _ := s.ModelSelection(sess)
	pc, ok := s.cfg.Providers.Registry[provName]
	if !ok || pc.APIKeyHelper != "" {
		return ""
	}
	lookup := os.LookupEnv
	if e := s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
		lookup = e.Lookup()
	}
	key := pc.APIKeyFrom(lookup)
	if key == "" && (pc.Type == "openai" || pc.Type == "anthropic") {
		// The key `sxh auth set` stored, which requests then use.
		target, _ := pc.KeyOrigin(lookup)
		key, _, _ = s.keys.storedFor(ctx, provName, target, false)
	}
	return keyFingerprint(sess.ID, key)
}

func keyFingerprint(salt, key string) string {
	if key == "" {
		return ""
	}
	h := sha256.Sum256([]byte("sxh-api-key-fp\x00" + salt + "\x00" + key))
	return hex.EncodeToString(h[:6])
}

// keyFingerprintToRecord is the fingerprint a turn of sess records: the
// current key's, when the session has none yet.
func (s *Services) keyFingerprintToRecord(ctx context.Context, sess *session.Session) string {
	if sess == nil || sess.Kind == session.KindSubagent || sess.Config[ConfigAPIKeyFingerprint] != "" {
		return ""
	}
	return s.KeyFingerprint(ctx, sess)
}
