#!/bin/sh
# sxh installer.
#
#   curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | sh
#
# Downloads the release archive for this machine, verifies its SHA-256
# checksum, and installs the two binaries `sxh` and `sxh-daemon` into
# $SXH_INSTALL_DIR (default ~/.local/bin). No sudo. Running it again
# upgrades in place.
#
# Environment:
#   SXH_VERSION        release to install, e.g. v0.2.0 or 0.2.0 (default: latest)
#   SXH_INSTALL_DIR    target directory (default: $HOME/.local/bin)
#   SXH_DOWNLOAD_BASE  base URL of the releases (default:
#                      https://github.com/jymchng/sxh/releases), for mirrors
#                      and tests. The installer reads
#                        <base>/latest                      (redirects to .../tag/<tag>)
#                        <base>/download/<tag>/<archive>
#                        <base>/download/<tag>/checksums.txt

set -eu

REPO="jymchng/sxh"
BASE="${SXH_DOWNLOAD_BASE:-https://github.com/$REPO/releases}"
BASE="${BASE%/}"

say() { printf '%s\n' "$*"; }
err() { printf 'install.sh: %s\n' "$*" >&2; }
die() {
	err "$*"
	exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }

# fetch URL FILE: download to a file.
fetch() {
	if have curl; then
		curl -fsSL --retry 2 -o "$2" "$1"
	elif have wget; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is required"
	fi
}

# final_url URL: print the URL after redirects.
final_url() {
	if have curl; then
		curl -fsSL -o /dev/null -w '%{url_effective}' "$1"
	elif have wget; then
		# wget prints every hop's Location header; the last one is final.
		wget -q -S --spider "$1" 2>&1 | sed -n 's/^ *[Ll]ocation: *\([^ ]*\).*/\1/p' | tail -n 1
	else
		die "curl or wget is required"
	fi
}

sha256_of() {
	if have sha256sum; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif have shasum; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	elif have openssl; then
		openssl dgst -sha256 "$1" | sed 's/^.*= *//'
	else
		die "sha256sum, shasum or openssl is required to verify the download"
	fi
}

detect_os() {
	os=$(uname -s)
	case "$os" in
	Linux) say linux ;;
	Darwin) say darwin ;;
	*) die "unsupported operating system: $os (sxh has builds for Linux and macOS; on Windows use WSL)" ;;
	esac
}

detect_arch() {
	arch=$(uname -m)
	case "$arch" in
	x86_64 | amd64) say amd64 ;;
	aarch64 | arm64) say arm64 ;;
	*) die "unsupported architecture: $arch (sxh has builds for amd64 and arm64)" ;;
	esac
}

resolve_tag() {
	if [ -n "${SXH_VERSION:-}" ]; then
		case "$SXH_VERSION" in
		v*) say "$SXH_VERSION" ;;
		*) say "v$SXH_VERSION" ;;
		esac
		return
	fi
	url=$(final_url "$BASE/latest") || die "cannot reach $BASE/latest (set SXH_VERSION to install a specific release)"
	tag=${url##*/}
	case "$tag" in
	v[0-9]*) say "$tag" ;;
	*) die "cannot determine the latest release from $BASE/latest (no release published yet?); set SXH_VERSION, e.g. SXH_VERSION=v0.2.0" ;;
	esac
}

main() {
	have tar || die "tar is required"
	have uname || die "uname is required"
	[ -n "${HOME:-}" ] || [ -n "${SXH_INSTALL_DIR:-}" ] || die "HOME is not set; set SXH_INSTALL_DIR"

	os=$(detect_os)
	arch=$(detect_arch)
	tag=$(resolve_tag)
	version=${tag#v}
	dir="${SXH_INSTALL_DIR:-$HOME/.local/bin}"
	name="sxh_${version}_${os}_${arch}"
	archive="$name.tar.gz"
	url="$BASE/download/$tag"

	tmp=$(mktemp -d "${TMPDIR:-/tmp}/sxh-install.XXXXXX") || die "cannot create a temporary directory"
	# shellcheck disable=SC2064 # expand $tmp now: it is a local of main
	trap "rm -rf '$tmp'" EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM

	say "Installing sxh $tag ($os/$arch) into $dir"
	fetch "$url/$archive" "$tmp/$archive" || die "download failed: $url/$archive (is there a $tag release with a $os/$arch build?)"

	want=""
	if fetch "$url/checksums.txt" "$tmp/checksums.txt" 2>/dev/null; then
		want=$(awk -v f="$archive" '{ n = $2; sub(/^\*/, "", n); if (n == f) { print $1; exit } }' "$tmp/checksums.txt")
	fi
	if [ -z "$want" ] && fetch "$url/$archive.sha256" "$tmp/$archive.sha256" 2>/dev/null; then
		want=$(awk '{ print $1; exit }' "$tmp/$archive.sha256")
	fi
	[ -n "$want" ] || die "no checksum published for $archive at $url; refusing to install an unverified download"
	got=$(sha256_of "$tmp/$archive")
	if [ "$got" != "$want" ]; then
		die "checksum mismatch for $archive
  expected $want
  got      $got
Nothing was installed."
	fi

	tar -xzf "$tmp/$archive" -C "$tmp" || die "cannot unpack $archive"
	for bin in sxh sxh-daemon; do
		[ -f "$tmp/$name/$bin" ] || die "$archive does not contain $bin"
	done

	mkdir -p "$dir" || die "cannot create $dir"
	for bin in sxh sxh-daemon; do
		# Copy next to the target, then rename: a running binary keeps its
		# old file, and an interrupted install never leaves half a binary.
		cp "$tmp/$name/$bin" "$dir/.$bin.new.$$" || die "cannot write to $dir"
		chmod 755 "$dir/.$bin.new.$$"
		mv -f "$dir/.$bin.new.$$" "$dir/$bin" || die "cannot install $dir/$bin"
	done

	say "Installed $dir/sxh and $dir/sxh-daemon ($("$dir/sxh" --version 2>/dev/null || say "sxh $version"))"
	case ":${PATH:-}:" in
	*":$dir:"*) ;;
	*)
		say ""
		say "$dir is not on your PATH. Add it, for example:"
		say "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.profile && . ~/.profile"
		;;
	esac
	say ""
	say "Start it in a project directory:"
	say "  cd your/project && sxh"
	say ""
	say "sxh needs a model provider. Set ANTHROPIC_API_KEY or OPENAI_API_KEY, or"
	say "describe providers in ~/.sxh/settings.json; sxh explains the options on first run."
	say "A daemon from an older version keeps running until: sxh daemon stop"
}

main "$@"
