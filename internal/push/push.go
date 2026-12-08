// Package push sends sxh's push notifications: Claude Code 2.1.337's
// PushNotification tool and its "Push when actions required" alerts,
// carried by self-hosted channels instead of Claude Code's Remote
// Control bridge (sxh sends nothing to Anthropic). The channels come
// from the pushNotifications setting:
//
//	"pushNotifications": {
//	  "ntfy":    {"url": "https://ntfy.example.org", "topic": "my-topic", "tokenEnv": "NTFY_TOKEN"},
//	  "webhook": {"url": "https://hooks.example.org/sxh", "headerName": "Authorization", "headerEnv": "SXH_PUSH_WEBHOOK_AUTH"}
//	}
//
// Secrets are never stored in settings: tokenEnv and headerEnv name the
// daemon's environment variables that hold them. Nothing is sent unless
// a channel is configured.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SettingKey is the settings key that holds the channels.
const SettingKey = "pushNotifications"

// Ntfy is an ntfy server (https://ntfy.sh, or a self-hosted one) and
// topic. TokenEnv names the environment variable holding an access
// token, sent as "Authorization: Bearer <token>".
type Ntfy struct {
	URL      string `json:"url"`
	Topic    string `json:"topic"`
	TokenEnv string `json:"tokenEnv,omitempty"`
}

// Webhook is a URL that receives a JSON POST per notification.
// HeaderEnv names the environment variable whose value is sent in the
// HeaderName header (default Authorization).
type Webhook struct {
	URL        string `json:"url"`
	HeaderName string `json:"headerName,omitempty"`
	HeaderEnv  string `json:"headerEnv,omitempty"`
}

// Config is the pushNotifications setting.
type Config struct {
	Ntfy    *Ntfy    `json:"ntfy,omitempty"`
	Webhook *Webhook `json:"webhook,omitempty"`
}

// Configured reports whether the setting is present at all (it turns
// the PushNotification tool on, as Claude Code's feature gate does).
func (c *Config) Configured() bool { return c != nil }

// HasTransport reports whether a channel reaches the user's phone or
// another device (Claude Code's Remote Control transport).
func (c *Config) HasTransport() bool {
	return c != nil && (c.Ntfy != nil || c.Webhook != nil)
}

// Parse reads the setting's value (decoded JSON). A nil value is "not
// configured" (nil Config, no error).
func Parse(v any) (*Config, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", SettingKey, err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks the channel URLs and names.
func (c *Config) Validate() error {
	if c == nil {
		return nil
	}
	if n := c.Ntfy; n != nil {
		if err := checkURL(n.URL); err != nil {
			return fmt.Errorf("ntfy.url: %w", err)
		}
		if strings.TrimSpace(n.Topic) == "" || strings.ContainsAny(n.Topic, "/?#") {
			return errors.New("ntfy.topic: a topic name is required (no / ? #)")
		}
		if err := checkEnvName(n.TokenEnv); err != nil {
			return fmt.Errorf("ntfy.tokenEnv: %w", err)
		}
	}
	if w := c.Webhook; w != nil {
		if err := checkURL(w.URL); err != nil {
			return fmt.Errorf("webhook.url: %w", err)
		}
		if w.HeaderName != "" && !validHeaderName(w.HeaderName) {
			return errors.New("webhook.headerName: not an HTTP header name")
		}
		if err := checkEnvName(w.HeaderEnv); err != nil {
			return fmt.Errorf("webhook.headerEnv: %w", err)
		}
	}
	return nil
}

func checkURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("an http or https URL is required")
	}
	return nil
}

func checkEnvName(s string) error {
	for i, r := range s {
		if r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return errors.New("not an environment variable name")
	}
	return nil
}

func validHeaderName(s string) bool {
	for _, r := range s {
		if r <= ' ' || r >= 0x7f || strings.ContainsRune("()<>@,;:\\\"/[]?={}", r) {
			return false
		}
	}
	return s != ""
}

// Kinds of Message.
const (
	KindPush        = "push_notification" // the PushNotification tool
	KindInputNeeded = "input_needed"      // an approval or question is waiting
)

// Message is one notification.
type Message struct {
	Title       string `json:"title"`
	Message     string `json:"message"`
	Kind        string `json:"kind"`
	SessionID   string `json:"session_id,omitempty"`
	SessionName string `json:"session_name,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	SentAt      string `json:"sent_at"`
}

// Sender posts messages to the configured channels.
type Sender struct {
	// Client sends the requests (default: a client with a 10 s timeout).
	Client *http.Client
	// Getenv reads the secrets' environment variables (default: none).
	Getenv func(string) string
}

// DefaultTimeout bounds one channel's request.
const DefaultTimeout = 10 * time.Second

func (s *Sender) client() *http.Client {
	if s != nil && s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: DefaultTimeout}
}

func (s *Sender) env(name string) string {
	if name == "" || s == nil || s.Getenv == nil {
		return ""
	}
	return s.Getenv(name)
}

// Send posts msg to every configured channel and returns the joined
// errors of those that failed (nil when all succeeded or none is
// configured).
func (s *Sender) Send(ctx context.Context, c *Config, msg Message) error {
	if !c.HasTransport() {
		return nil
	}
	if msg.SentAt == "" {
		msg.SentAt = time.Now().UTC().Format(time.RFC3339)
	}
	var errs []error
	if c.Ntfy != nil {
		if err := s.ntfy(ctx, c.Ntfy, msg); err != nil {
			errs = append(errs, fmt.Errorf("ntfy: %w", err))
		}
	}
	if c.Webhook != nil {
		if err := s.webhook(ctx, c.Webhook, msg); err != nil {
			errs = append(errs, fmt.Errorf("webhook: %w", err))
		}
	}
	return errors.Join(errs...)
}

// ntfy publishes with ntfy's plain POST API: the body is the message,
// the Title header the title.
func (s *Sender) ntfy(ctx context.Context, n *Ntfy, msg Message) error {
	target := strings.TrimRight(n.URL, "/") + "/" + url.PathEscape(n.Topic)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(msg.Message))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if msg.Title != "" {
		req.Header.Set("Title", headerSafe(msg.Title))
	}
	tag := "bell"
	if msg.Kind == KindInputNeeded {
		tag = "warning"
	}
	req.Header.Set("Tags", tag)
	if tok := s.env(n.TokenEnv); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return s.do(req)
}

// webhook posts the message as JSON.
func (s *Sender) webhook(ctx context.Context, w *Webhook, msg Message) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if v := s.env(w.HeaderEnv); v != "" {
		name := w.HeaderName
		if name == "" {
			name = "Authorization"
		}
		req.Header.Set(name, v)
	}
	return s.do(req)
}

func (s *Sender) do(req *http.Request) error {
	req.Header.Set("User-Agent", "sxh-push")
	resp, err := s.client().Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// headerSafe keeps a header value on one printable line, RFC 2047
// encoded when it is not ASCII (ntfy decodes it).
func headerSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	for _, r := range s {
		if r > 0x7e {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}
