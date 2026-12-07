package sxhhome

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// Account, sign-in, billing and telemetry storage: STORED, UNWIRED.
//
// Claude Code keeps, beside its conversations, what belongs to an
// Anthropic account: the OAuth tokens of a sign-in (.credentials.json),
// the account and organization it signed in to and the caches of its
// plan, limits and feature flags (keys of ~/.claude.json), the events
// its telemetry could not send (telemetry/), and the settings and
// limits an organization serves (remote-settings.json,
// policy-limits.json). sxh has no Anthropic sign-in, bills nothing and
// sends no telemetry, so nothing in sxh produces this data today.
//
// This file gives each of those items its place in ~/.sxh and its Go
// type, in Claude Code's shape, so that a later feature finds the
// storage ready. Until then:
//
//   - nothing in sxh calls these functions (a test fails when a package
//     outside this one starts to, so wiring is a decision, not an
//     accident);
//   - nothing here opens a network connection: the package imports no
//     network code, and there is no sender for the telemetry queue;
//   - no value of a user's ~/.claude is read or copied.
//
// Secrets: a token is a Secret. A Secret prints, logs and marshals as
// "[redacted]"; its value leaves the process only through
// WriteCredentials, into .credentials.json, which is created with mode
// 0600 in a 0700 directory, replaced atomically, never read by the
// export, feedback or migration-report code, and listed among the paths
// the model's tools may not touch (runtimedir.ProtectedPaths).

// Secret is a credential. It never appears in a log line, a formatted
// string or a JSON document: every such form is "[redacted]". Reveal
// returns the value.
type Secret string

const redacted = "[redacted]"

// Reveal returns the secret itself. Its only callers are the
// credentials file codec and, one day, the request that needs it.
func (s Secret) Reveal() string { return string(s) }

// String implements fmt.Stringer.
func (s Secret) String() string { return redacted }

// GoString implements fmt.GoStringer (%#v).
func (s Secret) GoString() string { return redacted }

// Format implements fmt.Formatter, so no verb (%s, %q, %x, %v, ...)
// prints the value.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

// LogValue implements slog.LogValuer.
func (s Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON writes "[redacted]": a Secret inside any structure that is
// marshalled for a client, a log or an export does not leak.
func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }

// MarshalText covers encoders that use text (map keys, YAML, ...).
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// ---- .credentials.json ----

// Credentials is .credentials.json: the tokens of a sign-in.
type Credentials struct {
	// ClaudeAiOauth is the sign-in of an Anthropic account.
	ClaudeAiOauth *OAuthTokens
	// MCPOAuth holds the tokens of MCP servers, by server key. sxh keeps
	// the tokens of its MCP servers in <data_dir>/mcp-oauth.json; this
	// key exists for the shape.
	MCPOAuth map[string]MCPOAuthEntry
	// Extra keeps the keys this version does not know, as they were.
	Extra map[string]json.RawMessage
}

// OAuthTokens is one OAuth sign-in.
type OAuthTokens struct {
	AccessToken  Secret
	RefreshToken Secret
	// ExpiresAt is in milliseconds since the epoch.
	ExpiresAt        int64
	Scopes           []string
	SubscriptionType string
	RateLimitTier    string
}

// MCPOAuthEntry is the sign-in of one MCP server.
type MCPOAuthEntry struct {
	ServerName   string
	ServerURL    string
	ClientID     string
	ClientSecret Secret
	AccessToken  Secret
	RefreshToken Secret
	ExpiresAt    int64
	Scope        string
}

// The wire forms hold the values; they exist only between
// Read/WriteCredentials and the file.
type oauthTokensWire struct {
	AccessToken      string   `json:"accessToken"`
	RefreshToken     string   `json:"refreshToken"`
	ExpiresAt        int64    `json:"expiresAt"`
	Scopes           []string `json:"scopes"`
	SubscriptionType string   `json:"subscriptionType,omitempty"`
	RateLimitTier    string   `json:"rateLimitTier,omitempty"`
}

type mcpOAuthWire struct {
	ServerName   string `json:"serverName"`
	ServerURL    string `json:"serverUrl"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken,omitempty"`
	ExpiresAt    int64  `json:"expiresAt"`
	Scope        string `json:"scope,omitempty"`
}

// CredentialsPath is the credentials file of the layout.
func (l Layout) CredentialsPath() string { return l.Join(CredentialsFile) }

// ReadCredentials reads .credentials.json. A missing file is an empty
// Credentials. A file that others can read is refused: its tokens must
// be considered seen.
func (l Layout) ReadCredentials() (*Credentials, error) {
	path := l.CredentialsPath()
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Credentials{}, nil
	}
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("sxhhome: %s has mode %04o: a credentials file must be readable by its owner only (chmod 600)", path, fi.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		// The error of the JSON package can quote the input: say only
		// that the file is not valid.
		return nil, fmt.Errorf("sxhhome: %s is not valid JSON", path)
	}
	c := &Credentials{}
	if v, ok := raw["claudeAiOauth"]; ok {
		var w oauthTokensWire
		if json.Unmarshal(v, &w) != nil {
			return nil, fmt.Errorf("sxhhome: %s: claudeAiOauth is not an object", path)
		}
		c.ClaudeAiOauth = &OAuthTokens{AccessToken: Secret(w.AccessToken), RefreshToken: Secret(w.RefreshToken),
			ExpiresAt: w.ExpiresAt, Scopes: w.Scopes, SubscriptionType: w.SubscriptionType, RateLimitTier: w.RateLimitTier}
		delete(raw, "claudeAiOauth")
	}
	if v, ok := raw["mcpOAuth"]; ok {
		var w map[string]mcpOAuthWire
		if json.Unmarshal(v, &w) != nil {
			return nil, fmt.Errorf("sxhhome: %s: mcpOAuth is not an object", path)
		}
		c.MCPOAuth = make(map[string]MCPOAuthEntry, len(w))
		for k, e := range w {
			c.MCPOAuth[k] = MCPOAuthEntry{ServerName: e.ServerName, ServerURL: e.ServerURL, ClientID: e.ClientID,
				ClientSecret: Secret(e.ClientSecret), AccessToken: Secret(e.AccessToken), RefreshToken: Secret(e.RefreshToken),
				ExpiresAt: e.ExpiresAt, Scope: e.Scope}
		}
		delete(raw, "mcpOAuth")
	}
	if len(raw) > 0 {
		c.Extra = raw
	}
	return c, nil
}

// WriteCredentials replaces .credentials.json: a private temporary file
// in the same directory, renamed over it, mode 0600. The directory is
// made with mode 0700 when missing.
func (l Layout) WriteCredentials(c *Credentials) error {
	if !l.Valid() {
		return errors.New("sxhhome: no directory")
	}
	out := map[string]any{}
	for k, v := range c.Extra {
		out[k] = v
	}
	if t := c.ClaudeAiOauth; t != nil {
		scopes := t.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		out["claudeAiOauth"] = oauthTokensWire{AccessToken: t.AccessToken.Reveal(), RefreshToken: t.RefreshToken.Reveal(),
			ExpiresAt: t.ExpiresAt, Scopes: scopes, SubscriptionType: t.SubscriptionType, RateLimitTier: t.RateLimitTier}
	}
	if len(c.MCPOAuth) > 0 {
		w := make(map[string]mcpOAuthWire, len(c.MCPOAuth))
		for k, e := range c.MCPOAuth {
			w[k] = mcpOAuthWire{ServerName: e.ServerName, ServerURL: e.ServerURL, ClientID: e.ClientID,
				ClientSecret: e.ClientSecret.Reveal(), AccessToken: e.AccessToken.Reveal(), RefreshToken: e.RefreshToken.Reveal(),
				ExpiresAt: e.ExpiresAt, Scope: e.Scope}
		}
		out["mcpOAuth"] = w
	}
	data, err := json.Marshal(out)
	if err != nil {
		return errors.New("sxhhome: credentials cannot be encoded")
	}
	return WriteFileAtomic(l.CredentialsPath(), data, 0o600)
}

// RemoveCredentials deletes .credentials.json (a sign-out).
func (l Layout) RemoveCredentials() error {
	err := os.Remove(l.CredentialsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ---- account keys of ~/.sxh.json ----

// OAuthAccount is the oauthAccount key of the global file: the account
// and organization of the sign-in. It identifies a person (name, email
// address), so it is written only to the global file (mode 0600).
type OAuthAccount struct {
	AccountUUID               string         `json:"accountUuid"`
	EmailAddress              string         `json:"emailAddress"`
	DisplayName               string         `json:"displayName,omitempty"`
	FullName                  string         `json:"fullName,omitempty"`
	AccountCreatedAt          string         `json:"accountCreatedAt,omitempty"`
	OrganizationUUID          string         `json:"organizationUuid"`
	OrganizationName          string         `json:"organizationName,omitempty"`
	OrganizationRole          string         `json:"organizationRole,omitempty"`
	OrganizationType          string         `json:"organizationType,omitempty"`
	OrganizationRateLimitTier string         `json:"organizationRateLimitTier,omitempty"`
	WorkspaceRole             *string        `json:"workspaceRole"`
	UserRateLimitTier         string         `json:"userRateLimitTier,omitempty"`
	SeatTier                  string         `json:"seatTier,omitempty"`
	BillingType               string         `json:"billingType,omitempty"`
	PlanDisplayName           string         `json:"planDisplayName,omitempty"`
	HasExtraUsageEnabled      bool           `json:"hasExtraUsageEnabled"`
	SubscriptionCreatedAt     string         `json:"subscriptionCreatedAt,omitempty"`
	TrialDurationDays         *int           `json:"claudeCodeTrialDurationDays,omitempty"`
	TrialEndsAt               string         `json:"claudeCodeTrialEndsAt,omitempty"`
	OnboardingFlags           map[string]any `json:"ccOnboardingFlags,omitempty"`
	ProfileFetchedAt          int64          `json:"profileFetchedAt,omitempty"`
}

// APIKeyResponses is customApiKeyResponses: the API keys (by their last
// characters) a user accepted or refused to use.
type APIKeyResponses struct {
	Approved []string `json:"approved"`
	Rejected []string `json:"rejected"`
}

// AccountState is the part of the global file that belongs to an
// Anthropic account, its billing and its feature flags. Each field is
// one top-level key of the file with Claude Code's name; the caches are
// kept as raw JSON (their content is the service's, not sxh's).
type AccountState struct {
	// UserID is the anonymous installation id telemetry uses; MachineID
	// the id of the computer.
	UserID    string `json:"userID,omitempty"`
	MachineID string `json:"machineID,omitempty"`
	// OAuthAccount is the signed-in account.
	OAuthAccount *OAuthAccount `json:"oauthAccount,omitempty"`
	// CustomAPIKeyResponses records the answers to "use this API key?".
	CustomAPIKeyResponses *APIKeyResponses `json:"customApiKeyResponses,omitempty"`
	// Billing and plan.
	HasAvailableSubscription       *bool           `json:"hasAvailableSubscription,omitempty"`
	SubscriptionNoticeCount        int             `json:"subscriptionNoticeCount,omitempty"`
	FirstTokenDate                 string          `json:"claudeCodeFirstTokenDate,omitempty"`
	CachedExtraUsageDisabledReason json.RawMessage `json:"cachedExtraUsageDisabledReason,omitempty"`
	CachedUsageUtilization         json.RawMessage `json:"cachedUsageUtilization,omitempty"`
	OverageCreditGrantCache        json.RawMessage `json:"overageCreditGrantCache,omitempty"`
	PassesEligibilityCache         json.RawMessage `json:"passesEligibilityCache,omitempty"`
	APICreditLinkStatusCache       json.RawMessage `json:"apiCreditLinkStatusCache,omitempty"`
	AdditionalModelCostsCache      json.RawMessage `json:"additionalModelCostsCache,omitempty"`
	// Models an account may use.
	ModelAccessCache            json.RawMessage `json:"modelAccessCache,omitempty"`
	OrgModelDefaultCache        json.RawMessage `json:"orgModelDefaultCache,omitempty"`
	AdditionalModelOptionsCache json.RawMessage `json:"additionalModelOptionsCache,omitempty"`
	// Feature flags and experiments (the "statsig" data of older
	// versions, GrowthBook in 2.1.337).
	CachedFeatureFlags          json.RawMessage `json:"cachedFeatureFlags,omitempty"`
	CachedFeatureFlagsAt        int64           `json:"cachedFeatureFlagsAt,omitempty"`
	CachedGrowthBookFeatures    json.RawMessage `json:"cachedGrowthBookFeatures,omitempty"`
	CachedGrowthBookFeaturesAt  int64           `json:"cachedGrowthBookFeaturesAt,omitempty"`
	CachedStatsigGates          json.RawMessage `json:"cachedStatsigGates,omitempty"`
	CachedDynamicConfigs        json.RawMessage `json:"cachedDynamicConfigs,omitempty"`
	CachedExperimentData        json.RawMessage `json:"cachedExperimentData,omitempty"`
	CachedExperimentFeatures    json.RawMessage `json:"cachedExperimentFeatures,omitempty"`
	MetricsStatusCacheByAccount json.RawMessage `json:"metricsStatusCacheByPrincipal,omitempty"`
	// Privacy settings of the account.
	PrivacyCheckupCache json.RawMessage `json:"privacyCheckupCache,omitempty"`
	GroveConfigCache    json.RawMessage `json:"groveConfigCache,omitempty"`
}

// accountKeys lists the JSON keys of AccountState.
func accountKeys() []string {
	t := reflect.TypeOf(AccountState{})
	keys := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	return keys
}

// Account reads the account keys of the global file.
func (g *Global) Account() (*AccountState, error) {
	a := &AccountState{}
	sub := map[string]json.RawMessage{}
	for _, k := range accountKeys() {
		if v, ok := g.Extra[k]; ok {
			sub[k] = v
		}
	}
	b, err := json.Marshal(sub)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, a); err != nil {
		return nil, errors.New("sxhhome: the account keys of the global file are not in the expected shape")
	}
	return a, nil
}

// SetAccount replaces the account keys of the global file (nil removes
// them: a sign-out). Call it inside Layout.UpdateGlobal.
func (g *Global) SetAccount(a *AccountState) error {
	for _, k := range accountKeys() {
		delete(g.Extra, k)
	}
	if a == nil {
		return nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	var sub map[string]json.RawMessage
	if err := json.Unmarshal(b, &sub); err != nil {
		return err
	}
	if g.Extra == nil {
		g.Extra = map[string]json.RawMessage{}
	}
	for k, v := range sub {
		g.Extra[k] = v
	}
	return nil
}

// ---- telemetry/ ----

// TelemetryEvent is one event of the telemetry queue. Claude Code keeps
// here the events it could not deliver, to retry later. sxh sends no
// telemetry: nothing creates an event, and there is no code that would
// deliver one.
type TelemetryEvent struct {
	EventType string          `json:"event_type"`
	EventData json.RawMessage `json:"event_data"`
}

// TelemetryPath is telemetry/1p_failed_events.<session>.<batch>.json.
func (l Layout) TelemetryPath(sessionID, batchID string) string {
	return l.Join(TelemetryDir, "1p_failed_events."+safeName(sessionID)+"."+safeName(batchID)+".json")
}

// WriteTelemetryBatch stores a batch of undelivered events (mode 0600).
func (l Layout) WriteTelemetryBatch(sessionID, batchID string, events []TelemetryEvent) error {
	if !l.Valid() || sessionID == "" || batchID == "" {
		return errors.New("sxhhome: a telemetry batch needs a directory, a session and an id")
	}
	if events == nil {
		events = []TelemetryEvent{}
	}
	b, err := json.Marshal(events)
	if err != nil {
		return err
	}
	return WriteFileAtomic(l.TelemetryPath(sessionID, batchID), b, 0o600)
}

// ReadTelemetryBatches returns the stored batches by file name.
func (l Layout) ReadTelemetryBatches() (map[string][]TelemetryEvent, error) {
	ents, err := os.ReadDir(l.Join(TelemetryDir))
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]TelemetryEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]TelemetryEvent{}
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "1p_failed_events.") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(l.Join(TelemetryDir), e.Name()))
		if err != nil {
			continue
		}
		var evs []TelemetryEvent
		if json.Unmarshal(data, &evs) == nil {
			out[e.Name()] = evs
		}
	}
	return out, nil
}

// RemoveTelemetry deletes the telemetry queue.
func (l Layout) RemoveTelemetry() error { return os.RemoveAll(l.Join(TelemetryDir)) }

// ---- statsig/ ----

// StatsigPath is a file of statsig/, where versions of Claude Code
// before the GrowthBook cache kept the feature-gate evaluations
// (statsig.cached.evaluations.<hash>, statsig.stable_id.<hash>,
// statsig.session_id.<hash>, statsig.last_modified_time.evaluations).
// name is the file name; it must be one of those forms.
func (l Layout) StatsigPath(name string) (string, error) {
	if !strings.HasPrefix(name, "statsig.") || name != safeName(name) {
		return "", fmt.Errorf("sxhhome: %q is not a statsig cache file name", name)
	}
	return l.Join(StatsigDir, name), nil
}

// WriteStatsig stores one statsig cache file (mode 0600).
func (l Layout) WriteStatsig(name string, data []byte) error {
	path, err := l.StatsigPath(name)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data, 0o600)
}

// ReadStatsig reads one statsig cache file (nil when missing).
func (l Layout) ReadStatsig(name string) ([]byte, error) {
	path, err := l.StatsigPath(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// ---- settings and limits an organization serves ----

// RemoteSettingsFile and PolicyLimitsFile are the caches of what an
// organization's administrators serve to a signed-in client.
const (
	RemoteSettingsFile = "remote-settings.json"
	PolicyLimitsFile   = "policy-limits.json"
)

// RemoteSettings is remote-settings.json: the managed settings served
// to the account, with the checksum the next request sends.
type RemoteSettings struct {
	UUID     string          `json:"uuid"`
	Checksum string          `json:"checksum"`
	Settings json.RawMessage `json:"settings"`
}

// PolicyLimits is policy-limits.json: the features an organization
// allows or forbids.
type PolicyLimits struct {
	Restrictions map[string]PolicyRestriction `json:"restrictions"`
}

// PolicyRestriction is one entry of PolicyLimits.
type PolicyRestriction struct {
	Allowed bool `json:"allowed"`
}

// WriteRemoteSettings stores remote-settings.json (mode 0600).
func (l Layout) WriteRemoteSettings(r *RemoteSettings) error {
	return l.writeJSON(RemoteSettingsFile, r)
}

// ReadRemoteSettings reads remote-settings.json (nil when missing).
func (l Layout) ReadRemoteSettings() (*RemoteSettings, error) {
	var r RemoteSettings
	ok, err := l.readJSON(RemoteSettingsFile, &r)
	if !ok || err != nil {
		return nil, err
	}
	return &r, nil
}

// WritePolicyLimits stores policy-limits.json (mode 0600).
func (l Layout) WritePolicyLimits(p *PolicyLimits) error { return l.writeJSON(PolicyLimitsFile, p) }

// ReadPolicyLimits reads policy-limits.json (nil when missing).
func (l Layout) ReadPolicyLimits() (*PolicyLimits, error) {
	var p PolicyLimits
	ok, err := l.readJSON(PolicyLimitsFile, &p)
	if !ok || err != nil {
		return nil, err
	}
	return &p, nil
}

func (l Layout) writeJSON(name string, v any) error {
	if !l.Valid() {
		return errors.New("sxhhome: no directory")
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(l.Join(name), b, 0o600)
}

func (l Layout) readJSON(name string, v any) (bool, error) {
	data, err := os.ReadFile(l.Join(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("sxhhome: %s is not valid", l.Join(name))
	}
	return true, nil
}

// safeName keeps the characters of an id that are safe in a file name.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), ".")
}
