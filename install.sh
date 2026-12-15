#!/bin/sh
# Gitbox installer (SRS §10.1, D-051).
#
# Read this script before you run it. Take it from a release, not from the
# default branch:
#
#   curl -fsSLO https://github.com/nishant-dd-24/gitbox/releases/download/vX.Y.Z/install.sh
#   less install.sh
#   sh install.sh --version vX.Y.Z
#
# What it does, and nothing more:
#   1. downloads the release archive for this machine, SHA256SUMS and its
#      signature from the project's GitHub releases, without signing in;
#   2. checks the signature on SHA256SUMS against the release key written
#      below, then the archive's checksum against SHA256SUMS;
#   3. puts the gitbox binary in ~/.local/bin (or --dir DIR).
# It needs no root, changes no shell start-up file, installs no service and
# runs nothing it downloaded except `gitbox --version` after the checks.
# Any check that fails stops it, and nothing is installed.

set -eu

REPO="nishant-dd-24/gitbox"
BASE="https://github.com/$REPO/releases/download"
API="https://api.github.com/repos/$REPO/releases/latest"

# The release signing key (D-018, D-051): one allowed_signers line,
# "gitbox-release namespaces=\"gitbox-release\" ssh-ed25519 AAAA...".
# Empty until the key is published; see --no-signature.
SIGNERS=''

usage() {
	cat <<'EOF'
usage: sh install.sh [--version vX.Y.Z] [--dir DIR] [--no-signature]

  --version vX.Y.Z  the release to install (default: the latest release)
  --dir DIR         where to put gitbox (default: ~/.local/bin)
  --no-signature    install with the checksum check only. Use it only while
                    no release key is published: the checksum comes from the
                    same place as the archive, so it catches a damaged
                    download, not a changed one.
EOF
}

say() { printf 'gitbox install: %s\n' "$*" >&2; }
die() { say "$*"; say "nothing was installed"; exit 1; }

version=""
dir="${HOME:?HOME is not set}/.local/bin"
nosig=0
while [ $# -gt 0 ]; do
	case "$1" in
	--version) [ $# -ge 2 ] || die "--version needs a value"; version=$2; shift 2 ;;
	--dir) [ $# -ge 2 ] || die "--dir needs a value"; dir=$2; shift 2 ;;
	--no-signature) nosig=1; shift ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown argument: $1" ;;
	esac
done

[ "$(id -u)" != 0 ] || die "run this as your own user, not root; Gitbox installs and runs without root"
[ "$(uname -s)" = Linux ] || die "Gitbox runs on Linux only (this is $(uname -s))"
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "no Gitbox build for $(uname -m); builds exist for x86_64 and aarch64" ;;
esac
case "$dir" in
/*) ;;
*) die "--dir must be an absolute path" ;;
esac

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q --https-only -O "$2" "$1"; }
else
	die "needs curl or wget"
fi
if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
	die "needs sha256sum or shasum"
fi
command -v tar >/dev/null 2>&1 || die "needs tar"

if [ -z "$SIGNERS" ] && [ "$nosig" = 0 ]; then
	die "this installer has no release key yet, so it cannot check the signature.
  Run it again with --no-signature to install with the checksum check only,
  or check the release by hand (docs/INSTALL.md)."
fi
if [ -n "$SIGNERS" ] && [ "$nosig" = 1 ]; then
	die "--no-signature is refused: this installer has a release key, and a
  release it cannot verify is not installed"
fi
if [ "$nosig" = 0 ]; then
	command -v ssh-keygen >/dev/null 2>&1 || die "needs ssh-keygen (OpenSSH) to check the signature"
fi

umask 077
tmp=$(mktemp -d "${TMPDIR:-/tmp}/gitbox-install.XXXXXXXX") || die "cannot make a temporary directory"
trap 'rm -rf "${tmp:?}"' EXIT INT TERM HUP

if [ -z "$version" ]; then
	fetch "$API" "$tmp/latest.json" || die "cannot read the latest release from GitHub"
	version=$(sed -n 's/^[[:space:]]*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' "$tmp/latest.json" | head -n 1)
	[ -n "$version" ] || die "cannot find the latest release's version"
fi
# A version is a tag like v1.2.3 or v1.2.3-rc.1; it becomes part of URLs
# and file names, so nothing else is accepted.
printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' ||
	die "not a release version: $version"

name="gitbox-$version-linux-$arch.tar.gz"
say "downloading Gitbox $version for linux/$arch"
fetch "$BASE/$version/$name" "$tmp/$name" || die "cannot download $name"
fetch "$BASE/$version/SHA256SUMS" "$tmp/SHA256SUMS" || die "cannot download SHA256SUMS"

if [ "$nosig" = 0 ]; then
	fetch "$BASE/$version/SHA256SUMS.sig" "$tmp/SHA256SUMS.sig" ||
		die "release $version has no signature (SHA256SUMS.sig)"
	printf '%s\n' "$SIGNERS" >"$tmp/allowed_signers"
	ssh-keygen -Y verify -f "$tmp/allowed_signers" -I gitbox-release -n gitbox-release \
		-s "$tmp/SHA256SUMS.sig" <"$tmp/SHA256SUMS" >/dev/null 2>&1 ||
		die "the signature on SHA256SUMS is NOT valid for the Gitbox release key"
	say "signature on SHA256SUMS: valid"
else
	say "signature: NOT CHECKED (--no-signature)"
fi

# Exactly one line must name the archive, as "<64 hex>  <name>".
want=$(awk -v n="$name" '$2 == n || $2 == "*" n { print $1; c++ } END { if (c != 1) exit 1 }' "$tmp/SHA256SUMS") ||
	die "SHA256SUMS does not list $name exactly once"
printf '%s\n' "$want" | grep -Eq '^[0-9a-f]{64}$' || die "SHA256SUMS has a malformed entry for $name"
got=$(sha256 "$tmp/$name")
[ "$got" = "$want" ] || die "checksum of $name does not match SHA256SUMS"
say "checksum: matches"

# The archive holds gitbox, LICENSE and README.md at its top level.
# Only gitbox is taken, and only if it is a regular file.
mkdir "$tmp/x"
tar -xzf "$tmp/$name" -C "$tmp/x" --no-same-owner --no-same-permissions gitbox 2>/dev/null ||
	die "the archive has no gitbox binary"
if [ ! -f "$tmp/x/gitbox" ] || [ -L "$tmp/x/gitbox" ]; then
	die "gitbox in the archive is not a regular file"
fi
chmod 0755 "$tmp/x/gitbox"
out=$("$tmp/x/gitbox" --version 2>&1) || die "the downloaded gitbox does not run here: $out"
case "$out" in
"gitbox $version "*) ;;
*) die "the downloaded gitbox reports '$out', not $version" ;;
esac

mkdir -p "$dir" || die "cannot create $dir"
# Write beside the target and rename, so a running gitbox is never
# half-replaced.
cp "$tmp/x/gitbox" "$dir/.gitbox.install.$$" || die "cannot write to $dir"
chmod 0755 "$dir/.gitbox.install.$$"
mv -f "$dir/.gitbox.install.$$" "$dir/gitbox" || { rm -f "${dir:?}/.gitbox.install.$$"; die "cannot write $dir/gitbox"; }
say "installed $dir/gitbox ($out)"

case ":${PATH:-}:" in
*":$dir:"*) ;;
*) say "$dir is not on your PATH; add it to run gitbox by name" ;;
esac
say "next: gitbox --check"
