# Installing Gitbox

Gitbox is one static binary for Linux (x86_64 or aarch64). It installs and
runs as your own user; it never needs root.

## With the installer

Take `install.sh` from a release, read it, then run it. Never pipe a script
from the default branch into a shell.

```sh
curl -fsSLO https://github.com/nishant-dd-24/gitbox/releases/download/vX.Y.Z/install.sh
less install.sh
sh install.sh --version vX.Y.Z
```

It downloads the archive for your machine, `SHA256SUMS` and its signature,
checks the signature against the release key written in the script and the
archive against `SHA256SUMS`, and puts `gitbox` in `~/.local/bin` (choose
another place with `--dir DIR`). If any check fails, nothing is installed.
It changes no shell start-up file: if `~/.local/bin` is not on your `PATH`,
it tells you.

Until the project publishes its release key, the installer cannot check a
signature and refuses to run unless you pass `--no-signature`. Then it
checks the checksum only, which catches a damaged download but not a
changed one, because the checksum comes from the same place as the archive.

Then run `gitbox --check` to see what this machine supports.

## By hand

```sh
v=vX.Y.Z; a=amd64   # or arm64
base=https://github.com/nishant-dd-24/gitbox/releases/download/$v
curl -fsSLO "$base/gitbox-$v-linux-$a.tar.gz" -O "$base/SHA256SUMS" -O "$base/SHA256SUMS.sig"

# The release key, from install.sh of the same release:
grep "^SIGNERS=" install.sh | sed "s/^SIGNERS='\(.*\)'$/\1/" > allowed_signers
ssh-keygen -Y verify -f allowed_signers -I gitbox-release -n gitbox-release \
  -s SHA256SUMS.sig < SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf "gitbox-$v-linux-$a.tar.gz" gitbox
install -m 0755 gitbox ~/.local/bin/gitbox
```

GitHub also records where each archive was built:
`gh attestation verify gitbox-$v-linux-$a.tar.gz --repo nishant-dd-24/gitbox`.

## From source

With Go 1.22 or newer: `make build` writes `bin/gitbox`.

## Removing Gitbox

Delete the binary (`rm ~/.local/bin/gitbox`). Your workspaces and recovery
snapshots are in `~/gitbox`; `gitbox --list` shows them and
`gitbox --destroy OWNER/REPO` deletes one.
