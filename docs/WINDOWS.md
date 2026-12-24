# Windows v1: identity and metadata isolation

*Status: accepted, 23 Dec 2026. Experiments E1 to E10 ran on 23 Dec, and E12 with Visual Studio on 24 Dec, in a Windows 11 test VM (§8). Nishant decided the open points on those two days (§9, D-086). Building began on 24 Dec (PLAN phase 19): Gitbox compiles and starts on Windows. Managed Mode opens a project that is already on the PC, saves checkpoints, keeps recovery copies and asks Visual Studio what is not saved; it signs in through the courier, downloads, uploads, backs up, signs out by itself and removes a finished project, and an installer puts it on lab PCs (19.1 to 19.17 and 19.19). Combining with a teammate's work on the page came last (19.21). The tests run against a stand-in for GitHub; on 24 Dec the same journeys were done by hand with real GitHub (19.20). [WINDOWS-GUIDE.md](WINDOWS-GUIDE.md) is the guide for students.* This is the feasibility study the Windows handover asks for before any implementation: the gap analysis of the current code (Stage 0), the Windows facts the design rests on, the identity options, a threat model, the design as the experiments left it, a recommendation and the results. Facts marked *docs* were read in Microsoft's and Go's documentation; facts marked *tested* were seen in the experiment named.

## 1. The answer in short

- **A standard user without administrator rights cannot keep Git metadata away from the IDE by access control.** Every identity a standard user can give the Git worker is the user's own token or a weaker copy of it (AppContainer, restricted token, lower integrity level). Windows checks those as an intersection with the user's access, so the worker can never reach a file that the IDE cannot (F-W1, F-W2). The only identities with access the user lacks are another account or a service identity, and creating either needs an administrator (F-W5).
- Without administrator rights, "the IDE cannot see `.git`" holds as a **layout** guarantee. No `.git` entry exists in the workspace, and the metadata lives under `%LOCALAPPDATA%`, so IDE Git integrations and ordinary tools never find a repository. A process that looks for the metadata on purpose can still read and change it.
- **The credential can be kept from ordinary processes, but not from a hostile process of the same user.** The token can live only in the memory of a courier process that other processes of the user cannot open: in E4 all 25 ways tried were refused, also from an unelevated administrator. Nothing is on disk, in the environment or in arguments, no Git process ever holds the token, and there is no endpoint to connect to (E8). That defeats the common credential stealers, which read files, credential stores and process memory with ordinary rights. It does not defeat malware aimed at Gitbox, which can replace a per-user Gitbox program, change how Gitbox is started, or take over the supervisor in the moment before it protects itself (E5). An elevated administrator reads the token from every variant (E4).
- On Windows v1, code from the workspace runs as the user: build scripts, package install scripts, IDE extensions. So "workspace code cannot reach the courier" (handover §2) is the same-user case above. Linux Trusted Mode does not claim it either (TRUSTED-MODE §2.1, D-073 e, THREAT_MODEL §7).
- **The experiments changed the design.** Git for Windows does not start in an AppContainer, so Git runs outside it and the courier is alone inside, with no child processes and no files (E7, E8). The first version of the courier's protection left all but one of its threads, and its token object, open to other processes of the user; §6.1 has the version that closed both (E4).
- **Visual Studio 2026 and 2022 work with it (E12).** An Empty ASP.NET Web Application (.NET Framework) was created, built, run, pulled into and switched between branches with no `.git` in the workspace. E12 also found five ways in which a student could lose work without noticing. Each has a remedy that needs no administrator (S7 to S11 in §10). Building the first stage found two more (S12, S13), and the check of a real shutdown a third (S14).
- **Recommendation (§7):** build a no-admin version first (Tier 1), and claim for it what Linux Trusted Mode claims, plus the Windows hardening below. Keep the courier protocol such that an administrator-installed service (Tier 2) can later hold the metadata and the credential. Tier 2 is the only Windows design in which a hostile same-user process cannot read or change the metadata, or take the credential.

## 2. What the current code assumes (Stage 0)

A Windows build of `main` (`GOOS=windows GOARCH=amd64`, Go 1.27.5, run 23 Dec) compiles 11 of 43 packages: gitobj, gitprep, installer, profile, ratelimit, sandboxfs, textdiff, textsafe, tui/theme, uiview, version. Thirteen fail on code of their own. The other 19 fail because they import those, and may show more once their imports build.

| Package | Linux-only use | Windows v1 |
|---|---|---|
| auth (`secret.go`) | `Mmap`, `Madvise`, `Mlock` | `VirtualAlloc` + `VirtualLock`, `WerRegisterExcludedMemoryBlock`. Used only in the courier (§6.1) |
| workspace (`workspace.go`, `ancestors.go`, `remove.go`) | owner uid and mode bits, `Flock`, `O_NOFOLLOW`, `openat` removal | owner SID and DACL checks, `LockFileEx`, `FILE_FLAG_OPEN_REPARSE_POINT`, handle-relative removal (`os.Root`, F-W14) |
| activity, logx, uistate, config | `Stat_t`, `O_NOFOLLOW`, `Flock` | the same file-safety layer as workspace |
| runtimedir | `XDG_RUNTIME_DIR`, `Statfs` (tmpfs check) | a directory under `%LOCALAPPDATA%\Gitbox\run` with a protected DACL; Windows has no memory-backed file system to require |
| cgroup | cgroup v2 limits, `kill` | Job objects (§6.1) |
| fdpass | `SCM_RIGHTS` | handles passed by inheritance (`PROC_THREAD_ATTRIBUTE_HANDLE_LIST`) or `DuplicateHandle` |
| fdguard | close-on-exec | Go makes handles non-inheritable, and children get only listed handles. The standard handles must be set explicitly for every child (F-W16) |
| pty | Linux `ptmx` ioctls | not needed in v1: there is no sandboxed terminal |
| sysfilter, apparmor | seccomp, AppArmor | none: Linux Isolated Mode only |

*State early on 24 Dec (PLAN 19.1 to 19.3; phase 19 of the plan has what followed):* the shared file checks are in `internal/fsafe`, the Windows calls in `internal/winsys`. 29 packages and `gitbox.exe` build for Windows, among them app, gitop, auth, broker, tui and web. session, trusted, recovery and hostcheck do not yet.

The 19 that fail only through their imports fall into two groups:

- **Linux Isolated Mode only:** backend/bwrap, backend/container, sandboxinit, shim, egress, verify. These should be left out of Windows builds by build tags, not ported.
- **Shared logic** that needs a platform file for the pieces above: session, trusted, recovery, gitop, broker, app, cli, tui, web, hostcheck, features, backend. `cmd/gitbox` imports `bwrap.InsideBinary` for `__probe` (main.go:39) and needs a per-platform dispatch file.

Other Linux behaviour with a Windows counterpart:

- **Signals:** SIGHUP and SIGTERM (D-083 b, D-085 g) correspond to console control events (`CTRL_CLOSE_EVENT` and the like).
- **systemd scope re-exec** (DESIGN §9) corresponds to Job objects.
- **The egress proxy** has no counterpart: there is no workspace sandbox to give network access through.

### Where the handover meets existing decisions

- **C1. The security goal versus its scope.** Handover §2 asks that workspace code never reach the credential process or its channel. The same section puts containing workspace code out of scope. On Windows v1 workspace code is a process of the user, so the goal is the same-user case of §1. Linux Trusted Mode states it as not claimed. Linux Isolated Mode meets it only because workspace code runs in a sandbox.
- **C2. Metadata ownership.** Linux Trusted Mode works on the user's own `.git`, with the user's Git configuration and hooks (D-072, D-074). Windows v1 combines native editing, as in Trusted Mode, with Gitbox-owned metadata, as in Isolated Mode. That is a third arrangement. It gets a mode and a name of its own, and starts from fresh clones only (D-4 and D-6 in §9). Linux stays as it is.
- **C3. Where the token lives.** On Linux the broker and the token are in the supervisor, which is non-dumpable (D-078 a and f, TRUSTED-MODE F8). The handover puts them in the courier, so the supervisor never holds them. That still keeps D-080 (b): the token's only copy is in a process of Gitbox's, and it ends with Gitbox. On Windows that difference is worth keeping: the supervisor runs the web server and has the user's default process descriptor, while the courier can be locked down from its creation (§6.1).
- **C4. The backend abstraction.** `Backend` and the profiles describe workspace sandboxes: mounts, namespaces, the system call filter. Windows v1 has no workspace sandbox. An `appcontainer` backend would confine only the courier, with its own capability set and verifier. That matches how Trusted Mode's network step already uses a backend (D-073 a).
- **C5. Repository-controlled code.** The handover expects the worker to run repository-controlled hooks and filters. With Gitbox-owned metadata a repository cannot bring any. Hooks and filter drivers live in the metadata's configuration and hooks folder, which a clone never copies. Only `.gitattributes`, `.gitmodules` and `.lfsconfig` in the working tree come from the repository. The worker runs repository-controlled code only where Gitbox turns hooks, filters, submodules or LFS on (D-2 and D-3 in §9).
- **C6. Broker, not credential helper (D-013).** On Linux, `git` reaches the broker inside a network namespace, so the token never enters `git`. Windows has no such namespace: a loopback broker would be open to every process of every user. In §6.1 the supervisor runs Git's own `fetch-pack` and `send-pack` and relays their requests to the courier over a pipe.

## 3. Windows facts the design rests on

| | Fact | Source | Status |
|---|---|---|---|
| F-W1 | An AppContainer token's access is the intersection of what its user and group SIDs are granted and what its AppContainer and capability SIDs are granted. | [Implementing an AppContainer](https://learn.microsoft.com/en-us/windows/win32/secauthz/implementing-an-appcontainer) | docs |
| F-W2 | A restricted token is checked twice, against its enabled SIDs and its restricting SIDs, and access needs both. Making one needs no privilege; it can only remove access. | [Restricted tokens](https://learn.microsoft.com/en-us/windows/win32/secauthz/restricted-tokens) | docs |
| F-W3 | An AppContainer SID is derived from a name (`DeriveAppContainerSidFromAppContainerName`). Starting a process in one takes `PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES` and no named privilege. | same as F-W1 | docs. *Tested* (E2): another process of the user starts one in Gitbox's container, knowing only the name |
| F-W4 | AppContainer processes run at low integrity, have no network without a capability (`internetClient` for outbound), and can opt out of ALL APPLICATION PACKAGES (less privileged AppContainer). | same as F-W1 | docs. *Tested* (E7): with `internetClient` a Go program reaches github.com over verified HTTPS; without it not even DNS works; loopback is refused by default. A less privileged AppContainer needs the `registryRead` capability before Go can even read a file, as Winsock does not start without it |
| F-W5 | Installing a service needs `SC_MANAGER_CREATE_SERVICE`, which by default only Administrators have. | [Service security](https://learn.microsoft.com/en-us/windows/win32/services/service-security-and-access-rights) | docs |
| F-W6 | Per-user services run as the signed-in user, from templates under HKLM. | [Per-user services](https://learn.microsoft.com/en-us/windows/application-management/per-user-services-in-windows) | docs |
| F-W7 | A new process gets its security descriptor from `lpProcessAttributes`, otherwise from the creator's token. The handle `CreateProcess` returns has full access regardless. | [CreateProcessW](https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-createprocessw), [Process security](https://learn.microsoft.com/en-us/windows/win32/procthread/process-security-and-access-rights) | docs |
| F-W8 | An ACE for OWNER RIGHTS (S-1-3-4) replaces the owner's implicit `READ_CONTROL` and `WRITE_DAC`. Without it, any process of the user could rewrite the courier's descriptor. | x/sys has `WinCreatorOwnerRightsSid`; not on the pages read | *tested* (E4): without the ACE another process rewrote the descriptor and dumped the memory; with it, refused |
| F-W9 | Another process of the user, without `SeDebugPrivilege`, cannot open the courier for `PROCESS_VM_READ` when its descriptor does not grant it. | process security page implies it, does not say it | *tested* (E4): refused |
| F-W10 | `HANDLE_LIST` (handles must be inheritable, `bInheritHandles` TRUE), `JOB_LIST` (Windows 10), `SECURITY_CAPABILITIES` (Windows 8), `CHILD_PROCESS_POLICY` (Windows 10, sandboxed processes only), `MITIGATION_POLICY` (Windows 7). | [UpdateProcThreadAttribute](https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-updateprocthreadattribute) | docs. *Tested* (E6): with `JOB_LIST` a process created suspended is already in the job |
| F-W11 | `WerRegisterExcludedMemoryBlock` keeps a memory block out of Windows Error Reporting dumps (Windows 10 1703). | [WerRegisterExcludedMemoryBlock](https://learn.microsoft.com/en-us/windows/win32/api/werapi/nf-werapi-werregisterexcludedmemoryblock) | docs |
| F-W12 | Microsoft services the user, process, session and AppContainer boundaries. UAC is defense in depth, and administrator to kernel is not a boundary. Administrator protection (Windows 11) is off by default. | [Servicing criteria](https://www.microsoft.com/en-us/msrc/windows-security-servicing-criteria), [Administrator protection](https://learn.microsoft.com/en-us/windows/security/application-security/application-control/administrator-protection/) | docs |
| F-W13 | Go's `SysProcAttr` on Windows has `Token`, `ProcessAttributes`, `ThreadAttributes`, `NoInheritHandles`, `AdditionalInheritedHandles` and `ParentProcess`, but no AppContainer or job. `golang.org/x/sys/windows` v0.47.0 (already in go.mod) has `CreateProcess`, attribute lists with `HANDLE_LIST`, jobs, `SetSecurityInfo`, named pipes, `VirtualLock`, `FlushFileBuffers`, `LockFileEx` and `TokenDefaultDacl`. It lacks the AppContainer profile functions, `SECURITY_CAPABILITIES`, `JOB_LIST` and the WER exclusion. Gitbox does not use it for any of this: packages that enforce something stay on the standard library (D-002), so all these calls are declared in `internal/winsys`. | `go doc`, module source | docs |
| F-W14 | `os.Root` keeps access beneath one directory and refuses reserved device names on Windows. It follows links only inside the root. | `go doc os.Root` | docs. *Tested* (E10): junctions out of the root, `..`, absolute and `\\?\` paths, `NUL` and alternate data streams are refused. `f.txt.`, `f.txt ` and `F.TXT` all open `f.txt`, so names must be compared the way Windows does |
| F-W15 | The `NUL` device grants Everyone, SYSTEM, Administrators and RESTRICTED, but no AppContainer. Git for Windows opens it first thing and ends with "could not open '/dev/null'". Changing the device's descriptor needs an administrator. | descriptor read in the VM | *tested* (E7) |
| F-W16 | A console child gets its parent's standard handles even with handle inheritance off, unless `STARTF_USESTDHANDLES` is set. | | *tested* (E9): the parent's pipes appeared in the child; with the flag set and empty handles, none did |
| F-W17 | `lpThreadAttributes` covers a new process's first thread only. Every later thread gets the default DACL of the process's token, and the Go runtime starts threads before any code of ours runs. | | *tested* (E4): all threads but the first were open for `THREAD_SET_CONTEXT` |
| F-W18 | `PROCESS_QUERY_LIMITED_INFORMATION` is enough to open a process's token, whose own DACL then lets the user duplicate it and change its default DACL. | | *tested* (E4) |
| F-W19 | In an AppContainer, using an invalid handle ends the process instead of returning an error. | | *tested* (E9) |
| F-W20 | A junction is a link to a folder that every account can make. Go's `filepath.EvalSymlinks` does not resolve it, and Git for Windows takes it for an ordinary folder: `git checkout -- sub/a.txt` writes into the folder that the junction `sub` leads to. With a symbolic link in the same place Git puts the folder back instead. | | *tested* (24 Dec, `TestDiscardNeverFollowsALink`): before the fix, discarding a file through a junction deleted one file outside the project and overwrote another |
| F-W21 | Git for Windows comes with `core.autocrlf=true` in its system configuration: files get CRLF on this PC and are stored with LF. | | *tested* (24 Dec, Git 2.56.1 as installed in the VM) |
| F-W22 | Visual Studio brings a complete Git of its own (2.56.1 in 2022 and 2026), with the small shell and the tools that `git rebase` calls. | | *tested* (24 Dec): the local Git journeys pass with it alone, with Git for Windows hidden |
| F-W23 | A file that is open for reading cannot be replaced by renaming another over it, unless the reader allowed deletion. A slow copy from an open file could so make another program's save fail. | | *tested* (24 Dec): Gitbox reads a file into memory, closes it, and only then stores the copy |
| F-W24 | After `FlushFileBuffers` on a file and on its folder, a file created and renamed there survives a power cut on NTFS; without them it may not. | | *tested* (24 Dec, three power cuts of the VM): all 1,401 snapshots written that way were intact; 153 files written beside them without it were lost |
| F-W25 | Where a repository has two names that differ only in case, Git for Windows writes both to one file and goes on. A submodule stays an empty folder, and a Git LFS file is a few lines of text. | [Git config, core.ignoreCase](https://git-scm.com/docs/git-config) | The names were checked against Windows' own case table (24 Dec); what Git does with them is from its documentation, not tested |
| F-W26 | A console program that loads `user32.dll` is not told of a sign-out or a shutdown through its console; it needs a window, which may be hidden. | [SetConsoleCtrlHandler](https://learn.microsoft.com/en-us/windows/console/setconsolectrlhandler) | *partly tested* (24 Dec): Gitbox's hidden window gets the messages and the session ends with its last copy. A real lock and a real shutdown reached it too; so did a real hibernation, with the copy made in the second in which Windows went down. Sleep (S3) is not available in the VM and was tried only with the message |
| F-W27 | Where Visual Studio is installed, `.html` files need not open in the browser: Windows asked which program to use, with Visual Studio 2026, 2022 and Code on its list. | | *tested* (24 Dec): Gitbox asks Windows for the program that web addresses open in and gives it the sign-in file |
| F-W28 | During a shutdown a program cannot count on starting another one. | | *seen, cause not proven* (24 Dec): at a real shutdown Gitbox got the message, but its last copy, which starts a helper and Git, failed; the VM was off 3 seconds after the command. Made by Gitbox alone, the copy was there after the next real shutdown. A failure is now recorded with its reason |
| F-W29 | Told by another program to save, Visual Studio asks nothing. Letters that the file's old code page has not, such as Hindi ones, are written as question marks, and a file that changed on the disk since it was opened is written over. Its own Ctrl+S asks in both cases. Saving a project saves the open files in it too. 2022 takes a file with plain letters only for one in the old code page; 2026 writes it as UTF-8, without a mark, and loses nothing there. | | *tested* (24 Dec, both versions; the changed file and the project in 2022 only): Gitbox does not save a file that would lose letters and says what to do, saves no project then, and makes two recovery copies before it has anything saved: the files as they are, and as the editor holds them |
| F-W30 | Visual Studio that runs as administrator cannot be asked by a program that does not. | | *tested* (24 Dec, 2022): Gitbox sees that it runs so and says it. While a dialog is open, and while it starts or closes, there is no answer either |
| F-W31 | When another program holds a file open, Git for Windows stops a fast-forward half way: some files are new, the commit is not. `git checkout` of a branch, and any command that cannot delete such a file, only warn and end with success: the old file stays under the new commit, and the next checkpoint would bring it back. | | *tested* (24 Dec, Git 2.56.1): Gitbox looks at every file first, undoes what a stopped fast-forward did, tries the files left over again and names those that stay |
| F-W32 | Visual Studio does not hold up a shutdown for unsaved typing, and Windows may end it before it tells Gitbox. Programs can ask to be told first. | [SetProcessShutdownParameters](https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-setprocessshutdownparameters) | *seen* (24 Dec, 2026): at a real shutdown Visual Studio was gone when Gitbox made its last copy, which so had only the saved files. Gitbox now asks to be told first. A real shutdown with Visual Studio 2022 confirmed it: the last copy, made in the same second as the command, had three unsaved lines, one of them in Hindi. The desktop was locked at the time; the VM was off 6 seconds later |
| F-W33 | A program starts in an AppContainer only from a file that the container may read. "Program Files" allows it to all of them, a folder of the user's to none. | | *tested* (24 Dec): Gitbox gives its container the right to read `gitbox.exe`, and starts from a copy in its private folder where it may not change the file's rights |
| F-W34 | An AppContainer must be registered for the account before a program starts in it. While it is being registered again, starting in it fails. Two accounts in the same Windows session cannot use one container at the same time. | | *tested* (24 Dec): several first starts at once, and two accounts over SSH. The container's name holds the account, and one Gitbox waits for another before it registers |
| F-W35 | With the tight list on its token, Windows' code inside the courier could neither look up a name nor check a certificate (E8's server had its own certificate and an address without a name). Inside a container an access list must name the user and the container, both. | | *tested* (24 Dec) against github.com: §6.1 step 6 and the certificate check |
| F-W36 | A program whose token has the tight default list ends at once (0xC0000142) if it is to get a console, even a hidden one. | | *tested* (24 Dec): the courier starts with `DETACHED_PROCESS` |
| F-W37 | A process that is started suspended and put into its job afterwards stays behind for good if its starter is killed in between: it never runs, never ends, and its program file cannot be replaced. `JOB_LIST` (F-W10) leaves no such moment. | | *tested* (24 Dec): 13 of 28 killed Gitboxes left a Git helper behind, found by GitHub's Windows runner; none since helpers are made inside their job |
| F-W38 | Revoking one GitHub App credential (`POST /credentials/revoke`) ends all of the user's sign-ins to the app, on every computer. A session elsewhere gets HTTP 401 from then on, also for a public repository. GitHub's documentation does not say so. | | *tested* (24 Dec) on github.com, whose security log shows the authorization and all of its credentials deleted together; Gitbox now says so and offers a new sign-in (D-084 f) |

The point that matters most: many Windows users are local administrators who run unelevated. UAC is not a boundary that Microsoft services (F-W12), so malware running as such a user can often elevate without asking. Against that, neither tier protects anything. The handover puts compromised administrators out of scope, and that exclusion covers more users on Windows than on Linux.

## 4. The identity options

| Mechanism | Can the worker reach what the IDE cannot? | Needs an administrator | Can another process of the user take the same identity? |
|---|---|---|---|
| AppContainer for the worker (Git does not start in one, F-W15) | No, intersection (F-W1) | No | Yes: the SID comes from a name (F-W3, E2) |
| Restricted token or low integrity for the worker | No, it only removes (F-W2) | No | Yes: any process can make one |
| Restricting the IDE instead (Gitbox starts it with a restricted token) | Only for IDE processes Gitbox starts. Single-instance editors such as VS Code hand the request to an instance already running unrestricted, and every program the IDE starts is restricted too | No | Every process Gitbox did not start keeps full access |
| Per-user service | No, it runs as the user (F-W6) | Yes, for the template | — |
| Service with a virtual account (`NT SERVICE\Gitbox`) | Yes, a different principal | Yes (F-W5) | No, user boundary (F-W12), unless the user is an elevated administrator |
| Separate local account | Yes | Yes. Its password must also be stored, or an S4U logon needs `SeTcbPrivilege` | No |
| Metadata out of the workspace | Not access control | No | — |

So the boundary the handover's table asks for ("IDE: denied") exists only with a service or another account. An AppContainer is still right for the courier: it needs only the network and two pipes, and confined there it can reach nothing else of the user's. It is not possible for the worker, because Git for Windows does not start in one (F-W15). Hooks do not need it for the credential's sake: a hook run by an ordinary worker was refused all 25 ways into the courier (E7).

## 5. Threat model

**Tier 1** (no administrator, per-user install):

| Actor | Git metadata | Credential | Asking the courier for a fetch or push | Recovery store |
|---|---|---|---|---|
| Ordinary tool not aimed at Gitbox (IDE Git integration, indexer, sync or backup tool) | does not find it (layout) | none on disk, in the environment or in arguments | no endpoint | not in the workspace |
| Hostile process of the user (malicious dependency, IDE extension, credential stealer) | reads and writes | refused if it only opens processes (E4). Can get it by replacing a per-user Gitbox program, changing how Gitbox is started, or taking over the supervisor's short-lived first process (E5) | the same ways, within the push policy | reads and writes |
| Hook or filter run by the worker | reads and writes | as the row above: it runs as the user. Opening the courier was refused (E7) | as the row above; it is given no handle to the courier | reads and writes |
| Worker | reads and writes | none | none | none |
| Supervisor | reads and writes | none, by design | holds the pipe ends | reads and writes |
| Courier | none: it opens no files | in its memory only | — | none |
| Administrator, or malware that elevated | everything | everything (E4) | everything | everything |

On a shared lab PC (§10) two of these rows are other students. The "ordinary tool" row covers the next student looking through the folders: the workspace, the metadata and the local recovery copies are readable until they are removed. The "hostile process" row covers a program that an earlier student left running or set to start.

**Tier 2** (administrator-installed service; it changes the second, third and fourth rows):

| Actor | Git metadata | Credential | Asking for a fetch or push | Recovery store |
|---|---|---|---|---|
| Hostile process of the user | none: owned by the service account | none: another principal | can connect to the service's pipe as the user and ask, within the push policy, while the session runs | none |
| Hook run by the worker | only its repository's, if the worker runs under a restricted token made from the service's (an AppContainer is ruled out by F-W15). If it runs under the service's full identity, a hook could read every user's metadata | none | none | none |
| Supervisor | only through the service | none | through the service | through the service |

Tier 2 adds administrator installs, updates and removal. It also adds a service that serves several users at once and keeps their state apart, and files the worker writes into the workspace that may belong to the service account (E11).

## 6. Proposed design

### 6.1 Tier 1

The supervisor runs Git, the courier talks to GitHub, and nothing else connects the two but a pair of pipes that the supervisor holds. E8 ran this end to end against a local server: fetch and push through a real `git`, with the token only in the courier.

**Courier start, in this order (all declared in `internal/winsys`, F-W13):**

1. Once per user, `CreateAppContainerProfile`, to get the container's SID (F-W34). The only capability is `internetClient`. The container gets the right to read `gitbox.exe` if it has none (F-W33). A less privileged AppContainer also works with `registryRead`, `lpacCom` and `lpacCryptoServices` added, and was not tried further.
2. Copy the supervisor's token (`DuplicateTokenEx`). The courier starts with this copy (`CreateProcessAsUser`, which needs no privilege for a copy of one's own token).
3. Make the pipes with a descriptor of their own, marking only the courier's ends inheritable.
4. Create a Job object: kill-on-close, one process, a memory limit, no breakaway.
5. Call `CreateProcessAsUser` with `EXTENDED_STARTUPINFO_PRESENT`, suspended, without a console (F-W36), with an absolute program path and a minimal environment (`SystemRoot`, and `LOCALAPPDATA`, without which an AppContainer process does not start). Pass:
   - an attribute list with `SECURITY_CAPABILITIES`, `HANDLE_LIST` (the pipe ends only) and `JOB_LIST`;
   - the pipe ends as standard handles, with `STARTF_USESTDHANDLES` (F-W16);
   - `D:P(A;;GA;;;SY)(A;;0x100000;;;OW)` as both `lpProcessAttributes` and `lpThreadAttributes`: SYSTEM full, the owner only `SYNCHRONIZE`, nothing for the user. It grants no query right, as that would open the token (F-W18).
6. Before its first instruction, through the full handle from step 5: the same list, with an entry for the container, becomes the default DACL of the courier's token, which protects the threads the Go runtime starts (F-W17). The token object gets one that lets it be read and copied, which Windows' own code inside needs (F-W35) and which nobody outside can use without a right to the process.
7. Let it run, `DuplicateHandle` a handle with only `SYNCHRONIZE`, `PROCESS_TERMINATE` and `PROCESS_QUERY_LIMITED_INFORMATION`, and close the full one (F-W7).

**Inside the courier:**

- Hold the token in `VirtualAlloc` memory that is locked and excluded from error reports (F-W11), and zero it at the end (D-080, D-084).
- Do the device-flow sign-in itself. GitHub's addresses are fixed in the program: no request can name another server.
- Check a server's certificate on one thread that works with a copy of the token with the ordinary default DACL. Windows creates things for that check which it must be able to open again (F-W35); the rest of the process keeps the tight one.
- Open no file and start no process: the job's limit of one process refuses it (E8).
- Answer typed requests on the pipes. The protocol is versioned and framed, with size limits and request IDs, in the style of the gitop protocol. Its operations are sign-in, list refs, exchange one request with `git-upload-pack` or `git-receive-pack`, revoke and stop. The courier adds the `Authorization` header and applies the push policy (D-039). There is no way to get the credential back out.

**Git without the token:** for a fetch the supervisor asks the courier for the server's refs, runs `git fetch-pack --stateless-rpc --stdin`, carries each request to the courier and each answer back, then updates the refs. For a push it does the same with `git send-pack --stateless-rpc`. This is how Git's own HTTPS program drives them. Git gets its standard pipes and nothing else. `--stateless-rpc` is not in Git's documented options, so the supported Git versions need a test (D-5). A `git-remote-gitbox` helper program was tried first and dropped: Git did not pass an extra inherited pipe down to it, even with `core.restrictInheritedHandles` off.

**Supervisor:** it takes from other programs of the user the right to read its memory, write to it or duplicate its handles as soon as it starts; they can still see it and end it. It holds the pipe ends and never the token. The design first had a two-step start: a first process that starts a second, protected one, and ends. In E5 a watcher opened a supervisor that protected itself after starting in 40 of 40 starts, in a window of about 25 ms, and never the second process of a two-step start (0 of 40), but the first one every time. So a program that waits for Gitbox to start wins either way, and against one that comes later both are equal. The second process would cost a second entry in the Task Manager and a second way for a start to fail, so Gitbox does without it (D-086 p). The supervisor's threads stay open: with the tight default DACL of the courier the files it creates could end up closed to their owner.

**Worker:** it runs `git --git-dir=<state>\git --work-tree=<workspace>`, outside any AppContainer (F-W15) and with an ordinary token: with the tight default DACL, hooks fail and Git no longer recognizes the user as the owner of the repository (E7, E8).

- Every `GIT_*` variable is removed. `GIT_INDEX_FILE` redirects Git even when `--git-dir` is given (E10).
- `GIT_CONFIG_NOSYSTEM=1` is set and the global configuration points at a file Gitbox wrote. Git then read only that file and the repository's own (E10).
- Hooks point at an empty folder (D-2).
- It gets only its own pipes and runs in its own job.
- Git must be located by asking it (`git --exec-path`): the current Git for Windows keeps its programs in `ucrt64`, earlier ones in `mingw64`.

**Layout:** metadata in `%LOCALAPPDATA%\Gitbox\state\repositories\<id>\git`, workspaces in `%USERPROFILE%\Gitbox\workspaces\<name>`. The workspace has no `.git`. `git submodule add` puts one there, and `git worktree add` puts one into the new worktree (E10), so Gitbox must refuse or handle both (D-3). VS Code sees no repository in such a workspace, and therefore offers "Initialize Repository" and "Publish to GitHub". Either would go around Gitbox, so Gitbox should notice a `.git` that appears and say so. The workspace root must not be a folder that OneDrive synchronizes, which Gitbox can detect and refuse.

### 6.2 Tier 2 (not in v1, D-1)

The service would run as a virtual account (`NT SERVICE\Gitbox`), installed with an MSI. State lives in `%ProgramData%\Gitbox\users\<user SID>\`, granted only to SYSTEM, Administrators and the service SID. Each user gets a pipe `\\.\pipe\gitbox-<user SID>` that grants only that user and refuses remote clients (`PIPE_REJECT_REMOTE_CLIENTS`). The service identifies the client by impersonating it. The courier is the service's child in an AppContainer, the worker its child under a restricted token. The protocol is the one in §6.1, so the UI and the application service do not change.

## 7. Recommendation

1. Make Windows v1's credential claim match Linux Trusted Mode's, and say so in the README and threat model. A hostile process of the same user is not protected against. What is claimed: no copy of the token outside the courier's memory, no endpoint, no token in any Git process, a courier other processes of the user cannot open, and no token in error reports.
2. Make the metadata promise a layout promise in Tier 1: no `.git` in the workspace, and IDE Git integrations see no repository. Do not call it access control.
3. Build Tier 1 first. The experiments give no reason against it; the next step is Stage 3 of the handover, with the design of §6.1. Keep the courier protocol independent of where the courier runs, so Tier 2 can follow without changing the UI or the application service.
4. If protection from malicious workspace code (dependencies, IDE extensions) is required for v1, Tier 2 is the only design that gives it, and v1 then needs an administrator install. Nishant accepted the limit for v1 (D-1); §10 says what it means on a shared account.

## 8. The experiments (Stage 1 and 2)

A small Windows-only test program, kept outside this repository with the test VM, ran each experiment and compared the outcome with what was expected. It used a fake token and a local Git server. Nothing signed in to GitHub; the only outside requests read a public repository.

**Test system:** Windows 11 Enterprise LTSC evaluation, 24H2, build 26100.1742 (no later updates), Defender and UAC on, Git for Windows 2.56.1 installed for all users, VS Code 1.151.1, Visual Studio 2026 Community 18.13 and, installed beside it, 2022 Community 17.14 (each with the workload "ASP.NET and web development" and the .NET Framework templates; IIS Express; LocalDB). Accounts: a standard user and an administrator.

| | Experiment | Result |
|---|---|---|
| E1 | An AppContainer process against folders granted to the user only, to its SID only, and to both | as expected: access only with both. The less privileged kind needs `registryRead` for Go's file functions (F-W4) |
| E2 | A second process of the user derives the AppContainer SID from the name and starts a process in it | as expected: it reads and writes the folders granted to both. The AppContainer is no boundary against the user's own processes |
| E3 | E1 with restricting SIDs | as expected: the same as E1 |
| E4 | 25 ways into the courier from another process: 12 process rights, reading the token's address, rewriting the descriptor, 5 thread rights, 4 token rights, a memory dump, a debugger | the table below |
| E5 | A watcher tries to open the supervisor while it starts, 40 times | protected by itself: opened 40 of 40. Started protected by a first process: 0 of 40, but the first process 40 of 40. The system hides object addresses from ordinary programs, so the courier cannot find out who holds a handle to it |
| E6 | Job object given at creation; limits, breakaway, killing the supervisor | as expected, also in an AppContainer: in the job before the first instruction, breakaway refused, limits hold, courier and child gone about 5 ms after the supervisor |
| E7 | Git and hooks in an AppContainer; what the container's network allows | **not as expected**: Git does not start (F-W15). A Go program in the container reaches github.com. A hook of an ordinary worker was refused all 25 ways into the courier |
| E8 | Fetch and push with the courier alone in the container (§6.1) | works. Each Git process seen was searched once while it ran, its arguments and environment included, and none held the fake token; the same search found it when Git was given the token. No TCP listener. The courier ended when its pipe closed. The local server needed a loopback exemption, set by the administrator for this test only |
| E9 | Handles in children | only the listed pipes, with one trap (F-W16) |
| E10 | Metadata outside the workspace: 37 Git commands in each of three workspaces (plain name, spaces, non-ASCII), a path over 260 characters, a poisoned environment, hostile paths, VS Code | all work, no `.git` in the workspace, and VS Code shows no repository, while it did show an ordinary clone |
| E11 | The Tier 2 service | not run: not in v1 (D-1) |
| E12 | Visual Studio 2026, then 2022, with a real project from "ASP.NET Web Application (.NET Framework)" > Empty, one Web Form and a LocalDB file in `App_Data`, in a workspace without `.git` | works, with five ways to lose work found: below |

E4 in detail, ways refused out of 25:

| Courier started with | Same user | Unelevated administrator, same user | Another standard user | Elevated administrator |
|---|---|---|---|---|
| no protection | 0 | 0 | 25 | 0 |
| tight descriptor without OWNER RIGHTS | 11 | 11 | 25 | reads the token |
| the first version of §6.1 | 15 | 15 | 25 | reads the token |
| §6.1 as it is now, with or without the AppContainer | **25** | **25** | 25 | reads the token |

E12 in detail. Git ran as the worker would, with `--git-dir` outside the workspace, while Visual Studio and in most steps IIS Express had the project open. **2026 and 2022 behaved the same in every step.** How fast the database is freed was timed in 2026 only, and the cases of the nested repository and the ignored database are Git's alone, so they were not repeated. Known differences: 2022 writes a `.sln` solution and 2026 a `.slnx`, their automation names differ, and the recovery copy came after 47 seconds in 2026 and after 2 minutes 26 seconds in 2022:

| Step | What happened |
|---|---|
| Create, build, F5 | works; the page read the database. Visual Studio wrote no `.git` |
| What Visual Studio says about Git | no dialog and no warning. Git Changes says "Git version control isn't being used yet" and offers "Create Git Repository..."; the status bar offers "Add to Source Control". Fetch, Pull and Push are greyed out |
| `git add -A` without an ignore list | **fails, exit 128, nothing is added**: Visual Studio holds `.vs\...\*.vsidx` open and lets nobody read it. With a Visual Studio ignore list it adds the 10 project files and the list. The list works in `<git-dir>\info\exclude` too, so the project needs no change |
| Database while the page runs | `.mdf` and `.ldf` cannot be read at all, by a copy or by Git. They were free again within seconds of stopping the app. `BACKUP DATABASE` through LocalDB, as the same user, worked while the page used the database |
| Pull with everything open | works, and the running page showed the change. If the project file changed, Visual Studio asks "Reload / Reload All / Ignore / Ignore All", then whether to stop the running app |
| Pull with **unsaved typing** in a file the pull changes, project file changed too | **the typing is lost.** "Reload All", the default button, drops it with no further question. Undo is empty, and no copy was found on the disk |
| The same, project file unchanged | Visual Studio warns, and "No" is the default. Saving after "No" writes the old file with the typing, so **the teammate's change is undone** by the next commit |
| Saving first, then the same pull | safe: Git refuses to overwrite the file, and the work can be committed before the merge |
| Asking Visual Studio | its automation object (`VisualStudio.DTE.18.0`, in 2022 `17.0`) answers another program of the same user in about 50 ms, also while the app runs: which files are unsaved, their text without saving them, and "save all". While a dialog is open it gives no usable answer |
| Switch branches while the app runs | works, and a folder that exists on one branch only comes and goes |
| "Create Git Repository" clicked **before** Gitbox's first commit | `git add -A` succeeds with a warning but stores only a pointer to the inner repository: **none of the student's files would be uploaded.** Files that Gitbox already tracks are not affected |
| A teammate commits a database that the student has too, ignored | the pull **replaces the student's database without a word**. `git merge --ff-only --no-overwrite-ignore` refuses instead. `git switch` does the same and has the same option. If the database is open, the pull stops halfway: some files are new, the commit is not |
| Crash of Visual Studio with unsaved typing | Visual Studio's own copy, written some time after the typing, was offered at the next start and restored the line. The copies are made on a timer, so later typing is not in them. They lie in `%LOCALAPPDATA%\Microsoft\VisualStudio\BackupFiles\<project>`, outside the workspace, and two more stayed there after the recovery |

Not covered:

- **Visual Studio:** versions before 2022, two Visual Studio windows at once, and Visual Studio started as administrator (Gitbox, running without those rights, may not reach its automation object). The repository made by "Create Git Repository" was imitated with Git, not by clicking the button.
- **Attacks:** the 25 ways are the direct ones. They do not include kernel bugs, replacing Gitbox's files, or changing how it is started.
- **Systems:** Windows 10, other Windows 11 builds, ARM64 and a per-user install of Git were not tried.
- **GitHub:** sign-in, revocation, and fetch or push against GitHub itself were not tried from the container.
- **Durability:** what survives a crash or power cut on NTFS belongs to Stage 6.

## 9. Decisions (Nishant, 23 and 24 Dec; D-086)

| | Question | Decision |
|---|---|---|
| D-1 | Is Tier 1's limit acceptable for v1? | Yes. §10 says what it means on a shared account |
| D-2, D-3 | Hooks, submodules, LFS | None in v1. This follows from the goal in §10, which needs none of them; it was not answered as a choice. Gitbox names the feature a repository needs and refuses it |
| D-4 | Existing clones | Fresh clones only. Gitbox refuses a folder with a `.git` and offers to clone the repository |
| D-5 | Windows versions | Windows 11 23H2 and later, x64. Only 24H2 has been tested |
| D-6 | Name | A mode of its own. Working name: Managed Mode |
| D-7 | Unsaved typing in the automatic backups | Included (24 Dec, after E12), although everyone with access to the repository can see it. §10, S2 |

## 10. Who it is for, and what that adds

Nishant's goal: students with a .NET Web Forms project or similar in **Visual Studio** pull their repository, work, and commit and push from Gitbox's web interface. They lose nothing when they forget to push or the PC crashes, and leave no credentials behind without having to think of signing out. The PCs have **one shared Windows account**, and files may or may not survive a restart.

What the design needs for that, beyond §6:

- **S1. Automatic backup to GitHub** (built, D-086 r)**.** Local copies do not help on a PC that is wiped or that the student does not return to. While signed in, Gitbox uploads the files that changed, with unsaved typing (S2), to a branch of its own, `gitbox/recovery/<session>/auto-<account number>` (beside the names of D-052), every few minutes and before each risky step. This changes D-023 for this mode only. The rules:
  - Each backup is one new commit that replaces the last, on top of the student's own checkpoints. For backups the courier's push policy (D-039) allows only the signed-in account's own backup branch. The student's own pushes keep the policy they have today.
  - Files that look like secrets are left out, as in `gitbox recover upload` (D-052), and the student is told which.
  - Everyone with access to the repository can see the branch, half-finished typing included. The sign-in screen says both, and signing in is what starts the backups.
  - The commit message carries `[skip ci]`, so that backups start no GitHub Actions run.
- **S2. Unsaved typing** (built, D-086 r)**.** Git sees only what is on disk, but Visual Studio tells Gitbox which files are unsaved and gives their text without saving them (E12). Each backup includes that text (D-7). The rules:
  - The backup holds the file as it stands in the editor and names it as not saved. The student's file and editor are left alone. Only backups do this: the student's own commits hold saved files.
  - The text goes through the same checks as a file: what looks like a secret stays out, and so does a file that Git ignores.
  - Where Visual Studio gives no usable answer, the backup holds the saved files, and Gitbox says that unsaved typing is not in it. The next backup asks again.
  - Gitbox already calls changes without a checkpoint "unsaved" (D-055), so this needs words of its own, such as "not saved in Visual Studio".
- **S3. Signing out by itself** (built, D-086 s)**.** A token that only the courier holds does not help when the student walks away: the next person sits in front of a signed-in Gitbox. Gitbox makes a last backup, revokes the token and stops the courier when Windows locks, sleeps, signs out or shuts down, and after a time without keyboard or mouse input on the whole PC. Activity in Gitbox alone is the wrong measure, because the student is working in Visual Studio. Signing in stays on the student's phone, so the PC's browser is never signed in to GitHub.
- **S4. Removing the project** (built, D-086 t)**.** When the student finishes, Gitbox offers to delete the workspace, its metadata and its local recovery copies, but only after it has checked against GitHub that every change is there. Files that Git ignores or that a backup left out are listed first. In Web Forms projects these can be the student's own data, such as a database in `App_Data`. Visual Studio's recovery copies of the project lie outside the workspace (E12) and belong to what is removed: on a shared account the next student is otherwise offered them.
- **S5. After a crash** (built, D-086 t)**.** The next start may be another student's. Gitbox shows that earlier work is on this PC and whether it is all on GitHub, does not open it unasked, and offers removal under the rule of S4. The token died with the courier (D-080), unrevoked until it expires.
- **S6. What the shared account does not allow** (the installation is built, D-086 v)**.** A program that an earlier student planted runs as the same user, which is the case Tier 1 does not protect against (§5). The part that can be closed without a service is replacing Gitbox itself: on lab PCs an administrator should install Gitbox once into `C:\Program Files`, where students cannot change it. A planted program that changes how Gitbox is started, or that records the screen and keyboard, remains. Only separate Windows accounts or Tier 2 go further, and against recording neither Gitbox tier helps.

E12 and the first stage of the build add eight rules. Without them a student loses work without noticing, or teammates get changes that nobody made:

- **S7. No pull or switch over unsaved typing.** Before each one Gitbox asks Visual Studio for unsaved files in this workspace. If there are any, it offers to save them, and then commits before it merges. If Visual Studio gives no usable answer, for example because a dialog is open, Gitbox waits and says why.
- **S8. An ignore list from the start.** Gitbox keeps a Visual Studio ignore list in the metadata (`info/exclude`), as the first commit and every backup fail without one. Patterns must match at any depth: Visual Studio puts the project one folder below the solution, where `App_Data/*.mdf` no longer matches but `*.mdf` does.
- **S9. Databases are named, and copied through LocalDB** (built, D-086 u)**.** A database in `App_Data` is ignored by the usual list and unreadable while it is open. Gitbox tells the student that it is not on GitHub, and offers a copy through LocalDB's own backup.
- **S10. A pull or switch never replaces an ignored file, and never stops halfway.** Gitbox passes `--no-overwrite-ignore`, and checks before it changes anything that every file it will write can be opened.
- **S11. A second repository is an error.** When a `.git` appears in the workspace, Gitbox stops committing and backing up, and says why. This is also the answer to a click on "Create Git Repository".
- **S12. Line endings as Git for Windows has them.** Visual Studio writes CRLF, and teammates who use Git for Windows store LF (F-W21). Managed Mode ignores the system's Git configuration, so its own must say `core.autocrlf=true`; otherwise every line of a file counts as changed for the rest of the team. A `.gitattributes` in the repository still decides first.
- **S14. Typing that was never saved is offered at the next start** (built, D-086 w)**.** A shutdown asks nobody whether to save. The last copy has the text, but a student who does not know that will not look for it.
- **S13. No junction in place of a folder.** A program can put a junction where the project has a folder, and Git for Windows then writes through it (F-W20). Discarding already refuses this. Before pull, switch, undo and restore, Gitbox checks that no folder on the way to a file it will write is a link of any kind.
