# Installing Gitbox

Gitbox is one program without dependencies: for Linux (x86_64 or aarch64),
where it installs and runs as your own user and never needs root, and for
[Windows 11](#windows).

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

## Windows

For lab PCs that students share, or a PC of your own. Needs Windows 11
23H2 or newer on x64, and
[Git for Windows](https://git-scm.com/download/win). What students then do
is in the [Windows guide](WINDOWS-GUIDE.md).

### 1. Register a GitHub App, once for all PCs

Students sign in through an app that belongs to you or your school. On
GitHub: Settings, Developer settings, GitHub Apps, New GitHub App.

- **Homepage URL:** any page of yours. **Webhook:** turn "Active" off.
- **Enable Device Flow:** on. Students type a code on their phone.
- **Expire user authorization tokens:** leave it on.
- **Repository permissions:** Contents, read and write. Add Workflows, read
  and write, only if the projects have files in `.github/workflows`; GitHub
  refuses every upload that changes one otherwise, backups included.
- **Where can this app be installed:** any account, if the repositories
  belong to the students.

Note the **Client ID**. It is not a secret. Gitbox needs no client secret
and no private key, so make none. The app then has to be *installed* on the
account or organisation that owns the repositories (the app's page, Install
App), for the repositories that students work in.

### 2. Install

Open **Windows PowerShell** with "Run as administrator":

```powershell
$v = 'vX.Y.Z'
Invoke-WebRequest "https://github.com/nishant-dd-24/gitbox/releases/download/$v/install.ps1" -OutFile install.ps1
notepad install.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1 -Version $v -ClientId YOUR_CLIENT_ID
```

It checks the same signature and checksum as the installer for Linux, and
says so if there is no release key yet (then `-NoSignature`, with the same
limits as above). It puts `gitbox.exe` and `config.json` with your client ID
into `C:\Program Files\Gitbox`, adds that folder to the PATH, and Gitbox to
the Start menu and to Settings, Apps. It installs no service, and nothing
that starts with Windows.

**Install it as an administrator on every PC that people share.** Then a
student's account cannot change the program or your settings. `-ForMe`
installs for one Windows account without an administrator, and whoever uses
that account can replace the program with one that takes the next person's
sign-in.

Settings for everybody go into `C:\Program Files\Gitbox\config.json`. A
file of the user's own, `%APPDATA%\Gitbox\config.json`, comes on top of it.
For example, to sign out after 5 minutes without input instead of 15:

```json
{ "auth": { "client_id": "YOUR_CLIENT_ID", "app": "your-app-name", "idle_sign_out": "5m" } }
```

`app` is the short name of the GitHub App, as in
`github.com/apps/your-app-name`. With it, Gitbox can give a student whom
GitHub does not let into a project a message for the project's owner that
says where to allow it.

If Windows refuses to run `install.ps1` although it was started as above, a
group policy allows signed scripts only. Smart App Control, where it is on,
may block `gitbox.exe`, because the program has no Windows code signature.

### 3. Update and remove

To update, end Gitbox on the PC and run the installer of the new version,
without `-ClientId`: the settings stay. To remove it, use Settings, Apps, or

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File "C:\Program Files\Gitbox\install.ps1" -Uninstall
```

Students' projects stay, and so do the copies of their work in
`AppData\Local\Gitbox` of each Windows account. To take a project off a PC
with a check that GitHub has all of it, use `gitbox --destroy OWNER/REPO`
before you remove Gitbox.

## From source

With Go 1.26 or newer: `make build` writes `bin/gitbox`. For Windows:
`go build -trimpath -o gitbox.exe ./cmd/gitbox`.

## Removing Gitbox on Linux

Delete the binary (`rm ~/.local/bin/gitbox`). Your workspaces and recovery
snapshots are in `~/gitbox`; `gitbox --list` shows them and
`gitbox --destroy OWNER/REPO` deletes one.
