// Command sxh is the sxh command-line client. It is a thin client: every
// subcommand is a JSON-RPC call to a running sxhd daemon through
// [github.com/sxh-io/sxh/pkg/client], and the CLI contains no execution
// logic of its own. Results are printed as indented JSON unless noted.
//
// # Usage
//
//	sxh daemon start|stop|status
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
//	sxh config validate [-config FILE]
//	sxh version
//
// Flags use the standard library flag package, so -flag and --flag are
// equivalent. Running sxh with no arguments or an unknown command prints
// usage and exits with status 2; errors exit with status 1 and a message
// "sxh: ..." on standard error.
//
// # Connection and configuration
//
// The CLI loads configuration with
// [github.com/sxh-io/sxh/internal/config.Load] (defaults, the JSON file
// named by SXH_CONFIG, then SXH_* environment variables) and connects with
// [github.com/sxh-io/sxh/pkg/client.DialUnix] to socket.path (by default sxh.sock in
// the runtime directory, see internal/runtimedir). SXH_AUTH_TOKEN, if set, is
// sent as the bearer token to authenticate against daemons that enable
// auth.tokens. The CLI only uses the Unix socket transport.
//
// # Subcommands
//
// daemon start launches the sxhd binary found next to the sxh executable
// (or else in PATH), forwarding any further arguments to it, and waits up
// to 10 seconds for it to answer health checks. daemon stop sends SIGTERM
// to the process recorded in <data_dir>/sxh.pid. daemon status prints
// runtime.health.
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
package main
