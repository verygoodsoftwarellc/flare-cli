#!/bin/sh
# Installs or upgrades flare-cli from its GitHub releases:
#
#   curl -fsSL https://raw.githubusercontent.com/verygoodsoftwarellc/flare-cli/main/install.sh | sh
#
# FLARE_CLI_VERSION pins a release (v0.6.0); the default is the latest.
# FLARE_CLI_INSTALL_DIR changes where it goes; the default is /usr/local/bin.
set -eu

repo=verygoodsoftwarellc/flare-cli
version=${FLARE_CLI_VERSION:-latest}
dir=${FLARE_CLI_INSTALL_DIR:-/usr/local/bin}

fail() {
  echo "flare-cli install: $*" >&2
  exit 1
}

case $(uname -s) in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "no install script build for $(uname -s); download one from https://github.com/$repo/releases" ;;
esac

case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "no build for $(uname -m); see https://github.com/$repo/releases" ;;
esac

# A shell running under Rosetta reports x86_64 on Apple Silicon.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ]; then
  arch=arm64
fi

case $version in
  latest) base=https://github.com/$repo/releases/latest/download ;;
  v*) base=https://github.com/$repo/releases/download/$version ;;
  *) base=https://github.com/$repo/releases/download/v$version ;;
esac

asset=flare-cli_${os}_${arch}.tar.gz

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    fail "needs curl or wget"
  fi
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    fail "needs sha256sum or shasum to check the download"
  fi
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM

download "$base/$asset" "$tmp/$asset" || fail "couldn't download $base/$asset (is $version a release?)"
download "$base/checksums.txt" "$tmp/checksums.txt" || fail "couldn't download $base/checksums.txt"

expected=$(awk -v asset="$asset" '$2 == asset {print $1}' "$tmp/checksums.txt")
[ -n "$expected" ] || fail "checksums.txt has no line for $asset"
actual=$(sha256 "$tmp/$asset")
[ "$actual" = "$expected" ] || fail "$asset doesn't match checksums.txt (got $actual, want $expected)"

tar -xzf "$tmp/$asset" -C "$tmp" flare-cli

need_sudo=
if ! mkdir -p "$dir" 2>/dev/null || [ ! -w "$dir" ]; then
  command -v sudo >/dev/null 2>&1 || fail "can't write to $dir: run as root, or set FLARE_CLI_INSTALL_DIR to a directory you own"
  echo "Installing to $dir with sudo"
  need_sudo=1
fi

as_owner() {
  if [ -n "$need_sudo" ]; then
    sudo "$@"
  else
    "$@"
  fi
}

# Renaming over the old binary works even while flare-agent is running it.
as_owner mkdir -p "$dir"
as_owner cp "$tmp/flare-cli" "$dir/.flare-cli.new"
as_owner chmod 0755 "$dir/.flare-cli.new"
as_owner mv -f "$dir/.flare-cli.new" "$dir/flare-cli"

echo "Installed $("$dir/flare-cli" --version) at $dir/flare-cli"

case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "$dir isn't on your PATH: add it, or run $dir/flare-cli" ;;
esac

if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet flare-agent 2>/dev/null &&
  systemctl show flare-agent -p ExecStart --value 2>/dev/null | grep -qF "path=$dir/flare-cli "; then
  echo "Restart flare-agent to run this version: sudo systemctl restart flare-agent"
fi
