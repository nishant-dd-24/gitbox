#!/bin/sh
# Sign a draft release on your own machine (D-051). CI never holds the key.
#
#   git fetch origin tag vX.Y.Z
#   scripts/sign-release.sh vX.Y.Z ~/.ssh/gitbox-release
#
# It downloads the draft's archives, SHA256SUMS, install.sh and install.ps1
# with gh, checks them against SHA256SUMS, rebuilds the tag from `git
# archive` with the Go version in its .go-version and compares every file
# in every archive with the rebuild, checks that the key matches the one in
# the tag's install.sh and install.ps1, and only then signs SHA256SUMS and
# uploads SHA256SUMS.sig. It does not publish: that stays your step.
set -eu

REPO="nishant-dd-24/gitbox"

say() { printf 'sign-release: %s\n' "$*" >&2; }
die() { say "$*"; say "nothing was signed or uploaded"; exit 1; }

[ $# -eq 2 ] || die "usage: scripts/sign-release.sh vX.Y.Z PRIVATE_KEY"
tag=$1
key=$2
printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || die "not a release version: $tag"
[ -f "$key" ] || die "no key at $key"
for c in git gh go ssh-keygen sha256sum tar; do
	command -v "$c" >/dev/null 2>&1 || die "needs $c"
done
cd "$(git rev-parse --show-toplevel)" || die "run this inside the Gitbox repository"
commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") || die "no tag $tag here; run: git fetch origin tag $tag"
draft=$(gh release view "$tag" --repo "$REPO" --json isDraft --jq .isDraft) || die "cannot read release $tag"
[ "$draft" = true ] || die "release $tag is already published; sign drafts only"

umask 077
tmp=$(mktemp -d "${TMPDIR:-/tmp}/gitbox-sign.XXXXXXXX") || die "cannot make a temporary directory"
trap 'rm -rf "${tmp:?}"' EXIT INT TERM HUP
mkdir "$tmp/dl" "$tmp/src" "$tmp/a" "$tmp/b"

say "downloading the draft of $tag"
gh release download "$tag" --repo "$REPO" --dir "$tmp/dl" \
	--pattern 'gitbox-*.tar.gz' --pattern SHA256SUMS --pattern install.sh --pattern install.ps1 || die "download failed"
(cd "$tmp/dl" && sha256sum --check --strict --quiet SHA256SUMS) || die "the draft's files do not match its SHA256SUMS"
for f in "$tmp"/dl/gitbox-*.tar.gz; do
	n=$(basename "$f")
	grep -q "  $n\$" "$tmp/dl/SHA256SUMS" || die "$n is not in SHA256SUMS"
done

git archive "$commit" | tar -x -C "$tmp/src"
for f in install.sh install.ps1; do
	cmp -s "$tmp/dl/$f" "$tmp/src/$f" || die "the draft's $f is not the one in $tag"
done
signers=$(sed -n "s/^SIGNERS='\(.*\)'\$/\1/p" "$tmp/src/install.sh")
[ -n "$signers" ] || die "install.sh in $tag has no release key; put the public key in it, then tag again"
[ "$(sed -n "s/^\$Signers = '\(.*\)'\$/\1/p" "$tmp/src/install.ps1")" = "$signers" ] || die "install.ps1 in $tag does not have install.sh's release key"
gover=$(cat "$tmp/src/.go-version")

short=$(git rev-parse --short=12 "$commit")
epoch=$(git log -1 --format=%ct "$commit")
say "rebuilding $tag with go$gover"
(cd "$tmp/src" && GOTOOLCHAIN="go$gover" sh scripts/build-release.sh "$tag" "$tmp/local" "$short" "$epoch") ||
	die "the rebuild failed"
cut -d' ' -f3 "$tmp/dl/SHA256SUMS" | sort >"$tmp/names.dl"
cut -d' ' -f3 "$tmp/local/SHA256SUMS" | sort >"$tmp/names.local"
cmp -s "$tmp/names.dl" "$tmp/names.local" || die "the draft and the rebuild have different archives"
while read -r n; do
	tar -tzf "$tmp/dl/$n" | sort >"$tmp/a.list"
	tar -tzf "$tmp/local/$n" | sort >"$tmp/b.list"
	cmp -s "$tmp/a.list" "$tmp/b.list" || die "$n holds other files than the rebuild"
	tar -xzf "$tmp/dl/$n" -C "$tmp/a"
	tar -xzf "$tmp/local/$n" -C "$tmp/b"
	while read -r m; do
		cmp -s "$tmp/a/$m" "$tmp/b/$m" || die "$m in $n differs from the rebuild"
	done <"$tmp/a.list"
	rm -rf "${tmp:?}/a" "${tmp:?}/b"
	mkdir "$tmp/a" "$tmp/b"
	say "$n matches the rebuild"
done <"$tmp/names.dl"

ssh-keygen -Y sign -q -f "$key" -n gitbox-release "$tmp/dl/SHA256SUMS" || die "signing failed"
printf '%s\n' "$signers" >"$tmp/allowed_signers"
ssh-keygen -Y verify -f "$tmp/allowed_signers" -I gitbox-release -n gitbox-release \
	-s "$tmp/dl/SHA256SUMS.sig" <"$tmp/dl/SHA256SUMS" >/dev/null 2>&1 ||
	die "the signature does not verify with the key in install.sh; is $key the release key?"
gh release upload "$tag" "$tmp/dl/SHA256SUMS.sig" --repo "$REPO" || die "upload failed"
say "signed $tag and uploaded SHA256SUMS.sig"
say "check the draft, then publish it: gh release edit $tag --draft=false --repo $REPO"
