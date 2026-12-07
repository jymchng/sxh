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
| `SXH_VERSION` | Install a specific release, such as `v0.2.0`. |
| `SXH_INSTALL_DIR` | Change the installation directory. Add it to `PATH`. |
| `SXH_DOWNLOAD_BASE` | Use a release mirror instead of the default GitHub releases URL. |

For example:

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | SXH_VERSION=v0.2.0 sh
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

Run the installer again to upgrade. Stop an already running daemon with
`sxh daemon stop` so that the next `sxh` starts the new version; sessions are
kept. To uninstall, stop the daemon and remove `sxh` and `sxh-daemon` from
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
