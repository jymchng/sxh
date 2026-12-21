# Captures for the 2.1.353 changelog triage (items 1 to 69), 2026-12-20

Rows: diff-2.1.351-2.1.353.md, D353-02 to D353-59.

How they were made: the linux-x64 binaries of 2.1.352 and 2.1.353,
`env -i` with HOME and CLAUDE_CONFIG_DIR on a fresh scratch home,
`ANTHROPIC_BASE_URL` on tests/parity's recording stub (parity-stub with
the `script.json` kept beside each capture), a dummy API key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_AUTOUPDATER=1`, a
dead `HTTPS_PROXY` with `NO_PROXY=127.0.0.1,localhost`. Never logged in.
`-p` runs used `--dangerously-skip-permissions`; terminal runs were in
tmux on a private socket, 110x40 (doctor: 150x70). Scratch paths are
left as they were (`/var/tmp/cc353/t353a/...`, no home path); the host's
address is replaced by 192.0.2.10 and the account's home by
`/home/xxxxxxxxx`.

| Folder | What |
|---|---|
| earlier-results/ | stdout of `-p --output-format json` for the parity scenario `bgbash` on 2.1.353: `result_index` 1 and `earlier_results` |
| find-prune-delete/ | Bash `find … -prune … -delete` on 2.1.352 (runs, deletes) and 2.1.353 (refused, exit code 2); the Grep and Glob lines show that neither tool is offered by default |
| folder-removed/ | the session folder moved (`mv`) or removed (`rm -rf`) by a Bash call, then a subagent: its `# Environment` in 2.1.352 (empty folder) and 2.1.353 |
| no-to-one/ | terminal, three calls in one reply, No on the first: screens and the tool results the next request carries, 2.1.352 and 2.1.353 |
| sleep-order/ | `cat a.txt`, `sleep 2`, `ls` in one reply: result times in 2.1.352 and 2.1.353 (stream-json timestamps) |
| webfetch-upgrade/ | WebFetch of `http://<host>:1/x` and `http://<host>/y` with nothing listening (settings `skipWebFetchPreflight: true`, the host in NO_PROXY) |
| whitespace-system/ | `-p --system-prompt "   "`: the request's system blocks |
| purge-shared/ | `claude purge -y .` in `my-app` whose project folder also holds a session of `my_app` and a `memory/` folder; the files left afterwards |
| plugin-validate-strict/ | `claude plugin validate --strict` of a plugin whose `commands`, `outputStyles` and `workflows` name `.txt` files |
| plugin-install-config/ | `claude plugin install pc@localmk --config endpoint=b` from a local marketplace, plugin already installed |
| doctor-sandbox-paths/ | `claude doctor` (2.1.353) with Windows-style sandbox paths in user settings |
