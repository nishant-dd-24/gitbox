#!/bin/sh
# Build the release archives and SHA256SUMS for one version (D-051).
#
#   scripts/build-release.sh vX.Y.Z OUTDIR [COMMIT EPOCH]
#
# Run from the top of a source tree. COMMIT and EPOCH default to the
# checked-out commit and its time; scripts/sign-release.sh passes them for
# a tree taken from `git archive`. The output depends only on the source,
# the version, COMMIT, EPOCH and the Go toolchain, so a rebuild of the same
# tag with the same Go (.go-version) gives the same binaries.
set -eu

die() { printf 'build-release: %s\n' "$*" >&2; exit 1; }

[ $# -eq 2 ] || [ $# -eq 4 ] || die "usage: scripts/build-release.sh vX.Y.Z OUTDIR [COMMIT EPOCH]"
v=$1
out=$2
printf '%s\n' "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || die "not a release version: $v"
if [ $# -eq 4 ]; then
	commit=$3
	epoch=$4
else
	commit=$(git rev-parse --short=12 HEAD)
	epoch=$(git log -1 --format=%ct HEAD)
fi
printf '%s\n' "$commit" | grep -Eq '^[0-9a-f]{7,40}$' || die "not a commit: $commit"
printf '%s\n' "$epoch" | grep -Eq '^[0-9]+$' || die "not a time: $epoch"
if [ ! -f go.mod ] || [ ! -d cmd/gitbox ]; then
	die "run this from the top of the Gitbox source tree"
fi
[ ! -e "$out" ] || die "$out exists; give a new directory"
mkdir -p "$out"

mod=github.com/nishant-dd-24/gitbox/internal/version
for t in linux-amd64 linux-arm64 windows-amd64; do
	st="$out/.stage-$t"
	exe=gitbox
	[ "${t%-*}" != windows ] || exe=gitbox.exe
	mkdir "$st"
	GOOS=${t%-*} GOARCH=${t#*-} CGO_ENABLED=0 go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X $mod.Version=$v -X $mod.Commit=$commit" -o "$st/$exe" ./cmd/gitbox
	cp LICENSE README.md "$st/"
	chmod 0755 "$st/$exe"
	chmod 0644 "$st/LICENSE" "$st/README.md"
	tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$epoch" --format=gnu \
		-C "$st" -cf - "$exe" LICENSE README.md | gzip -n -9 >"$out/gitbox-$v-$t.tar.gz"
	rm -r "${st:?}"
done
(cd "$out" && sha256sum gitbox-"$v"-*.tar.gz >SHA256SUMS)
printf 'build-release: %s\n' "$out/SHA256SUMS" >&2
cat "$out/SHA256SUMS" >&2
