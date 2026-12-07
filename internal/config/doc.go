// Package config defines the explicit, typed sxh configuration: built-in
// defaults, loading from a JSON file, environment overrides, programmatic
// overrides and validation.
//
// The daemon (sxh-daemon) and the CLI (sxh) start here: [Load] produces a validated [*Config]
// that the application layer
// ([github.com/sxh-io/sxh/internal/application]) uses to build every
// component (storage, actors, workers, providers, tools, permissions,
// artifacts), that [github.com/sxh-io/sxh/internal/server] uses for the
// transports and token authentication, and that the permission engine
// ([github.com/sxh-io/sxh/internal/permissions]) compiles into its rules.
// The user-facing reference of keys, environment variables and defaults is
// docs/configuration.md.
//
// # Key types
//
//   - [Config] is the root. Its sections are [Database], [Socket], [HTTP],
//     [Actor] (with [SupervisionPolicy]), [Workers], [Providers] (with
//     [ProviderConfig]), [Tools], [Permissions] (with [RuleConfig]),
//     [Artifacts], [Log] and [Auth].
//   - [Duration] is a [time.Duration] that decodes from either a string such
//     as "90s" or a number of nanoseconds, and encodes as a string. Use
//     [Duration.D] to get the [time.Duration].
//   - [Default] returns the built-in defaults; state lives under
//     ~/.sxh ($SXH_CONFIG_DIR), HTTP is enabled on 127.0.0.1:7600, and the
//     deterministic "fake" provider is the default provider.
//   - [Load] builds the final configuration, and [Config.Validate] checks it.
//   - [LoadRuntime] is what the sxh binaries use: it reads the settings
//     files ([RuntimeSources]: ~/.sxh/settings.json, the flag settings,
//     the managed settings),
//     does not build in the fake provider, detects a provider from
//     ANTHROPIC_API_KEY or OPENAI_API_KEY when none is configured, and
//     otherwise installs the "unconfigured" placeholder
//     ([Config.Unconfigured]).
//
// # Precedence
//
// [Load] applies, in order:
//
//  1. [Default];
//  2. the JSON file, if a path is given. The file is decoded over the
//     defaults, so omitted keys keep their default values; unknown keys are
//     an error. Provider registry entries are merged with the default
//     entries by name, whereas lists such as permissions.rules replace the
//     default list;
//  3. SXH_* environment variables (see below);
//  4. the overrides callback, which is where command-line flags are applied;
//  5. validation.
//
// So the effective order is defaults < file < environment < flags.
//
// # Environment
//
// Recognised variables are SXH_DATA_DIR, SXH_SHUTDOWN_TIMEOUT, SXH_DB_PATH,
// SXH_DB_BUSY_TIMEOUT, SXH_DB_MAX_CONNS, SXH_SOCKET_PATH, SXH_HTTP_ENABLED,
// SXH_HTTP_LISTEN, SXH_MAILBOX_CAPACITY, SXH_MAILBOX_POLICY,
// SXH_SUPERVISION_MAX_RESTARTS, SXH_WORKERS_EMBEDDED, SXH_LEASE_TTL,
// SXH_HEARTBEAT_INTERVAL, SXH_APPROVAL_WAIT_TIMEOUT, SXH_MAX_TURN_ITERATIONS,
// SXH_PROVIDER_DEFAULT, SXH_SHELL_TIMEOUT, SXH_MAX_OUTPUT_BYTES,
// SXH_DEFAULT_EFFECT, SXH_REQUIRE_TRUST, SXH_ARTIFACTS_DIR, SXH_LOG_LEVEL, SXH_LOG_FORMAT and
// SXH_AUTH_TOKEN. SXH_AUTH_TOKEN adds the given value as an admin token.
// SXH_PROVIDER_TYPE, SXH_PROVIDER_MODEL, SXH_PROVIDER_BASE_URL and
// SXH_PROVIDER_API_KEY_ENV modify the entry of the (possibly overridden)
// default provider. Empty values are ignored, and values that fail to parse
// as an integer, duration or boolean are silently ignored too, not
// reported.
//
// # Validation
//
// [Config.Validate] returns the first problem it finds. It requires, among
// other things: non-empty data directory, database path and socket path;
// positive database, actor, worker, tool and shutdown limits; a mailbox
// policy of block, fail or drop; a default provider that exists in the
// registry; provider types fake, openai, anthropic or the unconfigured
// placeholder, each with a model (and api_key_env for the two network
// types); permission effects allow, deny or ask, and no rule
// without tools; a log level of debug, info, warn or error and a format of
// json or text; and token roles observer, controller, approver or admin.
//
// # Secrets
//
// Provider API keys are never stored in configuration: a provider names the
// environment variable holding its key (api_key_env). Bearer tokens in
// auth.tokens are redacted in validation errors, and [RedactToken] renders a
// token safely for logs. An empty token map disables token authentication
// (local trust).
//
// # Concurrency
//
// The package has no global state apart from read-only validation tables.
// A [Config] returned by [Load] is a plain value tree meant to be built
// once at startup and then treated as read-only; it carries no locking, so
// callers that mutate it must synchronise themselves.
//
// # Usage
//
//	cfg, err := config.Load("/etc/sxh.json", func(c *config.Config) {
//		if socket != "" {
//			c.Socket.Path = socket // command-line flag wins
//		}
//	})
//	if err != nil { ... }
//	timeout := cfg.Workers.LeaseTTL.D()
package config
