# Releasing Gitbox

Releases follow D-051. CI builds; the maintainer signs and publishes. The
signing key never leaves the maintainer's machine.

## Once: the release key

```sh
ssh-keygen -t ed25519 -C gitbox-release -f ~/.ssh/gitbox-release
```

Put its public half as one line into `install.sh`, and the same line into
`install.ps1`, and commit both:

```sh
SIGNERS='gitbox-release namespaces="gitbox-release" ssh-ed25519 AAAA...'
```

```powershell
$Signers = 'gitbox-release namespaces="gitbox-release" ssh-ed25519 AAAA...'
```

Keep the private key offline or passphrase-protected. Losing it means a new
key in new installers; releases signed with the old one stay valid for
the installer that carries it.

## Each release

1. Bring the README's status table up to date and make sure CI is green.
2. Tag and push: `git tag vX.Y.Z && git push origin vX.Y.Z`. The release
   workflow builds the three archives, `SHA256SUMS` and provenance, and
   creates a draft release with `install.sh` and `install.ps1`.
3. Sign on your machine: `git fetch origin tag vX.Y.Z`, then
   `scripts/sign-release.sh vX.Y.Z ~/.ssh/gitbox-release`. It rebuilds the
   tag with the Go version in `.go-version`, compares every file in every
   archive with its own build, checks the key against the tag's
   `install.sh` and `install.ps1`, signs `SHA256SUMS` and uploads `SHA256SUMS.sig`. It
   refuses on any difference.
4. Look over the draft, then publish it:
   `gh release edit vX.Y.Z --draft=false --repo nishant-dd-24/gitbox`.

Changing the Go version for releases means changing `.go-version`.
