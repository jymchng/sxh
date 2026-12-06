# Installing sxh

## Install a release

The repository is private. Install and authenticate the [GitHub CLI](https://cli.github.com/) with `gh auth login`, using an account with access to `jymchng/sxh`. Then run:

```sh
(
  set -eu
  repo=jymchng/sxh
  tag=$(gh release view --repo "$repo" --json tagName --jq .tagName)
  case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) echo "Unsupported OS" >&2; exit 1 ;; esac
  case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "Unsupported architecture" >&2; exit 1 ;; esac
  name="sxh_${tag#v}_${os}_${arch}"
  archive="$name.tar.gz"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  gh release download "$tag" --repo "$repo" --dir "$tmp" --pattern "$archive" --pattern "$archive.sha256"
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$tmp" && sha256sum -c "$archive.sha256")
  else
    (cd "$tmp" && shasum -a 256 -c "$archive.sha256")
  fi
  tar -xzf "$tmp/$archive" -C "$tmp"
  dest=${SXH_INSTALL_DIR:-"$HOME/.local/bin"}
  mkdir -p "$dest"
  install -m 755 "$tmp/$name/sxh" "$tmp/$name/sxh-daemon" "$dest/"
  echo "Installed $tag to $dest"
)
```

This supports Linux and macOS on amd64 and arm64. On Windows, use WSL. It
requires `tar`, `install`, and either `sha256sum` or `shasum`. The command
verifies the release checksum and installs both binaries into `~/.local/bin`;
set `SXH_INSTALL_DIR` to choose another directory. Ensure the destination is on
your `PATH`, then run `sxh version`.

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

Run the release command again to upgrade. Stop an already running daemon with
`sxh daemon stop` so that the next `sxh` starts the new version; sessions are
kept. To uninstall, stop the daemon and remove `sxh` and `sxh-daemon` from
your installation directory. Session data and logs normally remain in
`~/.local/share/sxh`, with settings in `~/.config/sxh` and
`~/.local/state/sxh`; remove those separately only if you want to erase them.

If the command cannot find a release, check the `gh` login and repository
access. It stops before installation if a checksum is missing or does not
match. For first-run setup, continue to [Getting started](getting-started.md).
