// Command sxh-daemon is the sxh daemon: the long-running process that hosts the
// control plane (sessions, turns, approvals, events), the embedded actor
// runtime and execution workers, the SQLite store, and the public
// JSON-RPC transports. Clients ([github.com/sxh-io/sxh/pkg/client], the sxh
// command) never run agents themselves; they talk to this process.
//
// # Usage
//
//	sxh-daemon [-config file] [-db path] [-socket path] [-http addr] [-log-level level]
//	sxh-daemon -version
//
// The flags, all optional, are:
//
//	-config file     JSON configuration file (default: $SXH_CONFIG, then ~/.sxh/config.json)
//	-db path         override database.path
//	-socket path     override socket.path
//	-http addr       override http.listen (it does not enable the transport)
//	-log-level lvl   override log.level
//	-version         print the version and exit
//
// Configuration is resolved by
// [github.com/sxh-io/sxh/internal/config.LoadRuntime] in this order:
// built-in defaults, the JSON file, SXH_* environment variables, then the
// -db, -socket and -http flags. The file is the one named by -config, else
// by SXH_CONFIG, else ~/.sxh/config.json ($SXH_CONFIG_DIR/config.json
// when that is set) when it exists.
// The -log-level flag is applied afterwards by rebuilding the logger with
// the configured format. See docs/configuration.md for every setting.
//
// When no model provider is configured, one is detected from
// ANTHROPIC_API_KEY, then OPENAI_API_KEY. With neither, the daemon starts
// with the "unconfigured" placeholder provider: it serves clients and
// rejects turn.submit with an explanation. The deterministic fake
// provider is used only when the configuration names it.
//
// # Startup
//
// sxh-daemon builds the logger, then calls
// [github.com/sxh-io/sxh/internal/application.New], which opens and
// migrates the database, runs crash recovery and starts the actors,
// dispatcher and workers. It then starts the Unix socket transport,
// writes its process ID beside the socket (<socket>.pid, so `sxh daemon
// stop` with the same -config/-socket finds this daemon and no other
// sharing its data directory) and, if http.enabled is set, the HTTP and WebSocket transport (both from
// [github.com/sxh-io/sxh/internal/server]). A failure at any of these
// steps prints "sxh-daemon: ..." to standard error, releases what was started
// and exits with status 1.
//
// # Shutdown
//
// SIGINT or SIGTERM starts a graceful shutdown bounded by
// shutdown_timeout: open client connections are closed, the HTTP and Unix
// transports are stopped, the application is closed (draining workers,
// actors, the event dispatcher and storage, in that order) and the PID
// file is removed.
//
// # Single instance
//
// sxh-daemon holds an exclusive lock next to its database, so a second daemon on
// the same data fails fast instead of corrupting state. runtime.shutdown
// (admin) stops the daemon gracefully, like SIGINT and SIGTERM.
package main
