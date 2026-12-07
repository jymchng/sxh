// Package cli implements the sxh subcommands (`sxh daemon ...`, `sxh
// session ...` and so on). It is a thin client: every subcommand is a
// JSON-RPC call to a running sxh-daemon through
// [github.com/sxh-io/sxh/pkg/client], and the CLI contains no execution
// logic of its own. Results are printed as indented JSON unless noted.
//
// cmd/sxh calls [Run] when its first argument is one of [Commands];
// otherwise it starts the terminal UI.
//
// # Usage
//
//	sxh daemon start [-config FILE] [-socket PATH] [-db PATH] [-http ADDR] [-log-level LEVEL]
//	sxh daemon stop|status
//	sxh session create -name N -workspace DIR
//	sxh session list
//	sxh session get -id ID
//	sxh session attach -id ID [-role observer]
//	sxh session archive -id ID
//	sxh turn submit -session ID -input TEXT
//	sxh turn cancel -session ID -turn TURN_ID
//	sxh events replay -session ID [-after SEQ] [-limit 100]
//	sxh events subscribe -session ID
//	sxh worker list
//	sxh permission list
//	sxh permission approve|deny -id APPROVAL_ID [-note TEXT]
//	sxh message send [--from SESSION] TO TEXT
//	sxh message list [--sent] [--state S] [SESSION]
//	sxh peers [--session SESSION] [--all]
//	sxh memory list|show|search|save|edit|forget|export|import [--session SESSION] [--scope project|user]
//	sxh instructions show [--session SESSION]
//	sxh config validate [-config FILE]
//	sxh version
//
// SESSION and TO are a session id or name; without one the most recent
// session of the current directory's workspace is used. memory restore
// and verify are refused: sxh-daemon keeps no memory revisions.
//
// Flags use the standard library flag package, so -flag and --flag are
// equivalent. A subcommand without its action prints usage and exits with
// status 2; errors exit with status 1 and a message "sxh: ..." on
// standard error.
//
// # Connection and configuration
//
// The CLI loads configuration with
// [github.com/sxh-io/sxh/internal/config.LoadRuntime]: defaults, the
// settings files ([github.com/sxh-io/sxh/internal/config.RuntimeSources]:
// ~/.sxh/settings.json, the flag settings of --settings or
// SXH_DAEMON_SETTINGS, the managed settings), then SXH_* environment
// variables. It connects with
// [github.com/sxh-io/sxh/pkg/client.DialUnix] to socket.path (by default sxh.sock in
// the runtime directory, see internal/runtimedir). SXH_AUTH_TOKEN, if set, is
// sent as the bearer token to authenticate against daemons that enable
// auth.tokens. The CLI only uses the Unix socket transport.
//
// # Subcommands
//
// daemon start launches the sxh-daemon binary found next to the sxh
// executable (or else in PATH), detached, with its output appended to
// <data_dir>/daemon.log. It always passes the flag settings
// (-settings) and socket (-socket), so the daemon listens where the
// CLI looks. It waits up to 10 seconds for health checks and otherwise
// fails with the log path; when a daemon already answers on the socket
// it says so and starts nothing. daemon stop sends SIGTERM to the process
// recorded beside the socket (<socket>.pid) when it is a live sxh-daemon,
// and otherwise asks the daemon on the socket to stop (runtime.shutdown);
// it waits until the socket no longer answers. daemon status prints
// runtime.health. The daemon subcommands take -settings and -socket after
// the subcommand; `sxh --daemon-settings <file-or-json> <command>` (or
// --socket) also works, setting SXH_DAEMON_SETTINGS (SXH_SOCKET_PATH)
// for the command.
//
// session attach attaches as client "cli" with the given role (observer by
// default), then streams durable and ephemeral events live, from the
// current high-water mark, until interrupted; it does not replay history.
// events subscribe does the same without attaching. events replay pages
// durable history after a sequence cursor.
//
// turn submit and turn cancel first attach to the session as controller
// (ignoring attach errors), then call turn.submit or turn.cancel.
// permission approve and deny, and session archive, call the protocol
// methods directly without attaching first. The daemon authorises them
// through the connection's session attachment (approver or admin role), so
// they succeed only when the connection already holds that role. config
// validate loads and validates the configuration without contacting the
// daemon.
package cli
