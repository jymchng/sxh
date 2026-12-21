# The sandbox's Node note and variables in front of a command (D352-53, D352-11)

Claude Code 2.1.353 and 2.1.351, parity harness (stub API, stream-json,
`-p`), the settings of tests/parity/scenarios/sandbox.json (sandbox on,
`autoAllowBashIfSandboxed`, bubblewrap; `PARITY_EXTRA_PATH` naming a
socat), 2026-12-20 and 2026-12-21. Each run is one scripted reply per
Bash command; the tool results were read from the next request. No file
is kept: the results are the lists below.

## The note (2.1.353; not in 2.1.351)

Appended to the result of a sandboxed command whose output shows Node's
network error. After a failed command: `Exit code 1\n<output>\n\n<note>`
(after the `<sandbox_violations>` block and a blank line when there is
one); after a command that succeeded: `<output>\n<note>`. It is not part
of any system prompt of these runs.

Text: `If a Node.js program in this sandbox hit that network error: Node's built-in fetch, http and https skip the sandbox's proxy by default, so they cannot reach even allowed hosts. If the output shows that earlier steps took effect (a commit, a version bump, a database write), rerunning the command would do them twice: read the script first and repeat only the failed step. Otherwise, if the request is needed, rerun it in the sandbox with NODE_USE_ENV_PROXY=1 in front of the program (needs Node 22.21+ or 24.5+). Do not retry a host that the sandbox or the user refused. Leave the variable off other commands: it does not help database clients, and it can misroute requests to local servers.`

Output that gets it: `Error: getaddrinfo ENOTFOUND host`, `getaddrinfo
EAI_AGAIN`, `x ENOTFOUND y`, `TypeError: fetch failed`, `Error: "fetch
failed"`, `Error: connect EPERM 93.184.216.34:443`, `connect ENETUNREACH
10.0.0.1`.

Output that does not: curl's `Could not resolve host`, `ENOTFOUNDX`,
`line1\nENOTFOUND` (the word starting a later line), `connect EPERM
127.0.0.1:80`, `connect EPERM 0.0.0.0:1`, `connect EPERM ::1:80`, a bare
`fetch failed`, `my fetch failed`, `a: fetch failedx`; any output that
contains `NODE_USE_ENV_PROXY` or `--use-env-proxy`; any command that
contains `NODE_USE_ENV_PROXY=1`.

Bundle (2.1.352 and 2.1.353): the regular expressions
`(^| )(ENOTFOUND|EAI_AGAIN)( |$)|connect (ENETUNREACH|EPERM) (?!127\.|0\.)\d`,
`(^|: "?)fetch failed\b`, `NODE_USE_ENV_PROXY=1|--use-env-proxy`.

## Variables and the sandbox auto-allow

Runs without asking (2.1.353): `ls`, `X=1; ls`, `X=1`, `LANG=C ls`,
`NODE_ENV=test ls`, `touch b.txt`, `NODE_USE_ENV_PROXY=1; ls`,
`NODE_USE_ENV_PROXY=1 ls`, `NODE_USE_ENV_PROXY=1 node -e …`. The last
two ask on 2.1.351.

`This command requires approval` (both versions): `X=1 ls`, `FOO=bar
node -e …`, `NODE_USE_ENV_PROXY=1 X=1 ls`, `NODE_USE_ENV_PROXY=0 ls`,
`NODE_USE_ENV_PROXY=true ls`, `env NODE_USE_ENV_PROXY=1 ls`, `export
X=1`, `timeout 5 env X=1 ls`. `export NODE_USE_ENV_PROXY=1; ls`: `This
Bash command contains multiple operations. The following part requires
approval: export NODE_USE_ENV_PROXY=1`. `X=1 Y=2; ls`: `Variable
assignments in this command can't be checked before it runs`.

sxh before: no note; every command above ran under the auto-allow.
