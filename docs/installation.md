# Installing sxh

## Install a release

The installer supports Linux and macOS on amd64 and arm64. On Windows,
use WSL. It needs `tar`, `uname`, `curl` or `wget`, and a SHA-256 tool
(`sha256sum`, `shasum`, or `openssl`).

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | sh
```

It downloads the latest release, verifies its checksum, and installs `sxh`
and `sxh-daemon` in `~/.local/bin` without sudo. Make sure that directory is
on your `PATH`; for example, add this to your shell configuration:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Restart the shell or reload its configuration, then check `sxh version`.
The installer supports these environment variables:

| Variable | Purpose |
| --- | --- |
| `SXH_VERSION` | Install a specific release, such as `v0.1.68`. |
| `SXH_INSTALL_DIR` | Change the installation directory. Add it to `PATH`. |
| `SXH_DOWNLOAD_BASE` | Use a release mirror instead of the default GitHub releases URL. |

For example:

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | SXH_VERSION=v0.1.68 sh
```

## Build from source

Install the Go version specified in [go.mod](../go.mod) and Git, then run:

```sh
git clone https://github.com/jymchng/sxh
cd sxh
make build
./bin/sxh version
```

The build produces `bin/sxh` and `bin/sxh-daemon`. Run `./bin/sxh` or add
the checkout's `bin` directory to your `PATH`; keep the two binaries together
so the client can find the daemon. The build does not require CGO.

## Upgrade or uninstall

Upgrade with `sxh update` (also `sxh upgrade`): it downloads the latest
release, checks its checksum and replaces `sxh` and `sxh-daemon` side by
side in the directory of the running `sxh`. `sxh install <version>` (or
`stable`, `latest`) installs a given release; running the installer
again does the same as `sxh update`. A running daemon restarts onto
the new binary by itself once no turn is running (it checks its binary
every 5 seconds; `sxh daemon restart` does it at once); sessions are
kept, and running turns are suspended and resumed (`sxh respawn --all`
also restarts the background sessions on the new version). A running
`sxh` keeps its version until you start it again. Every `sxh`, `sxh -p`
and `sxh daemon start` also restarts a daemon whose binary was replaced
since it started, a rebuild with the same version too, but never onto
an older version.

**Automatic updates.** Like Claude Code, an interactive `sxh` from a
release checks for a newer release when it starts and every 30 minutes,
and installs it in the background (under `~/.sxh/update.lock`, so two
`sxh` do not install at once). The running `sxh` keeps its version; the
notifications row then reads `✔ Update installed · Restart to update`,
or `✘ Auto-update failed · Run sxh doctor`. It follows the same settings
as `sxh update`. `DISABLE_AUTOUPDATER=1` (in the environment or a
settings file's `env`) turns it off; so do `DISABLE_UPDATES=1`, which
also makes `sxh update` refuse ("Updates are disabled by your
administrator. …"), `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, and
`"autoUpdates": false` in `~/.sxh.json` for an installation that `sxh
install` did not make. A build from source never updates itself.

`sxh update` follows `$SXH_DOWNLOAD_BASE`, the managed
`downloadsMirrorUrl` (https only), and the settings `autoUpdatesChannel`
(`latest` or `stable`) and `minimumVersion` (it never installs a release
below it). A development build (one not built by a release) refuses to
update itself. Managed `requiredMinimumVersion` and
`requiredMaximumVersion` stop every command except `update`, `install`
and `doctor` until the version is in range. To uninstall, stop the daemon and remove `sxh` and `sxh-daemon` from
your installation directory. Session data, logs and settings normally
remain in `~/.sxh`, with the state file `~/.sxh.json`; remove those
separately only if you want to erase them.

Versions up to 0.1.27 used `~/.config/sxh`, `~/.local/state/sxh` and
`~/.local/share/sxh`. Newer versions read only `~/.sxh` and do not move
the old files: when upgrading, stop the daemon with the old version
(`sxh daemon stop`), install, and move the files by hand before the
first start, with the commands in
[storage layout, section 7](cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand).
Sessions without activity for 30 days are deleted at the first start
unless `cleanupPeriodDays` in `~/.sxh/settings.json` sets a longer
period.

If the installer cannot find a release, specify an available `SXH_VERSION`;
if a checksum is missing or does not match, it refuses the install. For
first-run setup, continue to [Getting started](getting-started.md).
