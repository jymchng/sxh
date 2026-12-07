package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// tokenFileName is the file, inside the daemon's data directory, that
// holds the bearer token the daemon generates for its HTTP and WebSocket
// transports when no auth.tokens are configured.
const tokenFileName = "http.token"

// DefaultTokenFile returns the default location of the daemon's
// generated HTTP token: $SXH_DATA_DIR/http.token, else
// $SXH_CONFIG_DIR/http.token, else ~/.sxh/http.token. A daemon of a
// version before the ~/.sxh directory kept it in
// ~/.local/share/sxh/http.token: that file is used when the new one does
// not exist.
func DefaultTokenFile() string {
	if dir := os.Getenv("SXH_DATA_DIR"); dir != "" {
		return filepath.Join(dir, tokenFileName)
	}
	if dir := os.Getenv("SXH_CONFIG_DIR"); dir != "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, tokenFileName)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(home, ".sxh", tokenFileName)
	if _, err := os.Stat(path); err != nil {
		if old := filepath.Join(home, ".local", "share", "sxh", tokenFileName); fileExists(old) {
			return old
		}
	}
	return path
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// ReadTokenFile reads a bearer token from a token file.
func ReadTokenFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", fmt.Errorf("client: token file %s is empty", path)
	}
	return tok, nil
}

// resolveToken fills opts.Token for an HTTP or WebSocket dial when the
// caller gave none. An explicit Options.TokenFile is always read (and a
// failure is an error). Otherwise the default token file is tried, but
// only for a loopback URL: the local daemon's token is never sent to
// another machine.
func resolveToken(opts *Options, rawURL string) error {
	if opts.Token != "" {
		return nil
	}
	if opts.TokenFile != "" {
		tok, err := ReadTokenFile(opts.TokenFile)
		if err != nil {
			return fmt.Errorf("client: token file: %w", err)
		}
		opts.Token = tok
		return nil
	}
	if !isLoopbackURL(rawURL) {
		return nil
	}
	if path := DefaultTokenFile(); path != "" {
		if tok, err := ReadTokenFile(path); err == nil {
			opts.Token = tok
		}
	}
	return nil
}

func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HTTPStatusError reports that the daemon's HTTP transport refused a
// request before the protocol was reached: 401 (missing or invalid
// token), 403 (Host or Origin not allowed) or 415 (wrong Content-Type).
type HTTPStatusError struct {
	StatusCode int
	Reason     string
}

func (e *HTTPStatusError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("client: http %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
	return fmt.Sprintf("client: http %d: %s", e.StatusCode, e.Reason)
}

// refusalFrom turns a refused HTTP response into an *HTTPStatusError. It
// returns nil for a response that is not a transport refusal.
func refusalFrom(resp *http.Response) error {
	if resp == nil {
		return nil
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusUnsupportedMediaType:
	default:
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	// The daemon answers {"error": "<reason>", "status": N}.
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &body)
	return &HTTPStatusError{StatusCode: resp.StatusCode, Reason: body.Error}
}
