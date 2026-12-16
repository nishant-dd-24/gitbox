# Gitbox SRS Addendum: Trusted Mode

Received from Nishant on 2026-12-16, saved as written (headings and the
table set as Markdown). Plan: PLAN.md Phase 18. Decisions: DECISIONS.md
D-071 onward.

---

Trusted Mode — Disposable Git Management Environment

- Document Type: Software Requirements Specification Addendum
- Project: Gitbox
- Target Release: Post-v0.1 / Release planning subject to implementation feasibility
- Status: Proposed
- Applies To: Gitbox core architecture, session management, authentication, Git operations, recovery, and user interfaces

## 1. Purpose

This addendum introduces Trusted Mode, a second operating mode for Gitbox.

Trusted Mode is intended for users who already have a development environment they trust and want to continue using their preferred editors, terminals, compilers, build tools, and other applications without running their development workflow inside Gitbox's sandbox.

In this mode, Gitbox acts as a disposable Git management environment. It provides Git operations, repository management, authentication, credential handling, recovery, and the other Gitbox workflows without taking ownership of the user's development environment.

The existing Isolated Mode remains responsible for providing a disposable, sandboxed development environment.

Both modes must share the same core Gitbox application services and user-facing workflows wherever possible.

## 2. Product Model

Gitbox shall support two distinct operating modes.

### 2.1 Isolated Mode

Isolated Mode provides a disposable development environment.

Gitbox manages:

- Development environment creation and teardown.
- Filesystem and process isolation.
- Editor and terminal execution within the sandbox.
- Git operations.
- Authentication and credential handling.
- Repository recovery.
- Session lifecycle and cleanup.

The existing Isolated Mode requirements remain unchanged unless explicitly amended elsewhere.

### 2.2 Trusted Mode

Trusted Mode provides a disposable Git management environment while allowing the user to retain their native development environment.

Gitbox manages:

- Git operations and workflows.
- Repository state inspection.
- Authentication and credential brokerage.
- Ephemeral credential storage.
- Branch and commit management.
- Recovery and checkpoint management.
- Session lifecycle and cleanup.
- Gitbox CLI, TUI, and web interfaces.

The user retains control over:

- Their editor and IDE.
- Their terminal sessions.
- Compilers and interpreters.
- Build systems and development tools.
- Development processes.
- Native filesystem and repository access.

Gitbox must not require the user to move their development workflow into a Gitbox-managed sandbox.

### 2.3 Core distinction

The two modes have different security objectives:

| Security objective | Isolated Mode | Trusted Mode |
|---|---|---|
| Protect development processes from the host | Yes | No |
| Protect host resources from untrusted development processes | Yes, within documented limits | No |
| Protect authentication credentials | Yes | Yes |
| Mediate authenticated Git operations | Yes | Yes |
| Provide repository recovery | Yes | Yes |
| Provide disposable session state | Yes | Yes |
| Manage the user's editor | Within sandbox | No |

Trusted Mode must never claim the process or filesystem isolation guarantees of Isolated Mode.

## 3. Architectural Requirements

### 3.1 Shared application services

Both modes MUST use the same logical application services for common Gitbox functionality.

The following services SHOULD be shared:

- Repository service.
- Git operation service.
- Authentication service.
- Credential broker.
- Recovery manager.
- Session manager.
- Configuration service.
- Logging and diagnostics.
- User interface application services.

Mode-specific implementations may exist behind defined interfaces, but the two modes MUST NOT become independent implementations of Gitbox's Git workflows.

### 3.2 Mode-specific infrastructure

The architecture MUST separate Gitbox's core application logic from environment-specific infrastructure.

Proposed logical interfaces:

- "ExecutionBackend": manages isolated execution environments.
- "WorkspaceProvider": provides repository workspace access.
- "CredentialProvider": supplies authenticated Git operations without unnecessarily exposing credentials.
- "SessionProvider": manages the lifecycle of a Gitbox session.
- "RepositoryProvider": provides repository access and state inspection.

Trusted Mode MUST NOT instantiate a sandbox backend merely to satisfy an abstraction designed for Isolated Mode.

The implementation MAY introduce additional interfaces where required by the final architecture.

### 3.3 Namespace and process model

Trusted Mode SHOULD investigate operating within the logged-in user's namespace and native user environment.

The implementation MUST establish precisely which namespaces, filesystem mounts, process boundaries, file descriptors, and IPC mechanisms are used.

The following are design constraints:

1. Trusted Mode must not assume that a shared user namespace provides meaningful isolation from other processes belonging to that user.
2. Gitbox must not claim arbitrary host-process containment in Trusted Mode.
3. Authentication and credential handling must have an explicitly documented security boundary.
4. Gitbox must not unnecessarily inherit or expose host credentials, environment variables, sockets, or other sensitive resources.
5. The architecture must account for the fact that native development processes can directly access the selected repository.

The final namespace and process architecture MUST be documented in an Architecture Decision Record (ADR).

## 4. Functional Requirements

### 4.1 Repository Management

TR-REPO-001: Trusted Mode MUST support opening an existing native host repository.

TR-REPO-002: Gitbox MUST operate on the selected repository rather than requiring a separate working copy.

TR-REPO-003: Gitbox MUST detect the repository's current state, including:

- Current branch.
- Working-tree changes.
- Staged changes.
- Untracked files.
- Existing commits.
- Remote configuration.
- Merge and rebase states.
- Relevant repository metadata.

TR-REPO-004: Gitbox MUST detect changes made by external applications while a Gitbox session is active.

TR-REPO-005: Gitbox MUST handle concurrent repository modifications safely. It must not assume that the repository remains unchanged between inspection and execution.

TR-REPO-006: Gitbox MUST provide clear feedback when an external application or process prevents an operation from completing safely.

### 4.2 Git Operations

Trusted Mode MUST retain the Git functionality available through Gitbox's supported workflows.

This includes, where implemented in the shared Git service:

- Status inspection.
- Diff inspection.
- Staging and unstaging.
- Commits.
- Branch creation, switching, and deletion.
- Fetch and pull.
- Push.
- Merge.
- Rebase.
- Cherry-pick.
- Revert.
- Reset.
- Tag management.
- Remote management.
- Conflict inspection and resolution workflows.
- Repository history inspection.
- Recovery operations.

The mode MUST preserve Gitbox's existing safety requirements.

In particular:

- Destructive operations MUST be explained before execution.
- Gitbox MUST NOT silently discard user changes.
- Recovery checkpoints SHOULD be created before destructive operations where feasible.
- Operations that risk irreversible data loss MUST be blocked when adequate protection cannot be established.
- Force pushes and history rewriting MUST follow the existing experience-level safeguards.

### 4.3 Authentication and Credential Management

Authentication is a primary responsibility of Trusted Mode.

TR-AUTH-001: Gitbox MUST support the authentication workflows defined by the core SRS.

TR-AUTH-002: Credentials MUST be stored in ephemeral session storage wherever possible.

TR-AUTH-003: Raw authentication tokens MUST NOT be exposed to:

- The user's editor.
- Arbitrary terminal commands.
- Repository scripts.
- Git hooks.
- Build processes.
- Shell environment variables.
- Command-line arguments.
- Logs or diagnostic output.

TR-AUTH-004: Gitbox SHOULD mediate authenticated network operations through a dedicated credential broker or equivalent controlled mechanism.

TR-AUTH-005: The credential broker MUST distinguish trusted Gitbox operations from arbitrary repository-controlled execution.

TR-AUTH-006: Credentials MUST NOT be written into persistent repository configuration or files unless explicitly required by a documented, user-approved integration.

TR-AUTH-007: Gitbox MUST attempt to revoke applicable remote credentials during session cleanup where supported.

TR-AUTH-008: Failure to revoke remote credentials MUST be reported accurately. Local credential deletion must not be represented as successful remote revocation.

TR-AUTH-009: The authentication architecture MUST account for Git hooks, credential helpers, external transport helpers, filters, signing programs, and other mechanisms capable of executing arbitrary code.

TR-AUTH-010: The implementation MUST NOT assume that using a Git credential helper alone provides sufficient credential isolation.

### 4.4 Git Operation Mediation

Gitbox SHOULD provide a controlled interface for authenticated Git operations.

The design MUST distinguish between:

1. Git operations initiated through Gitbox.
2. Git operations initiated directly by the user's host environment.
3. Arbitrary repository-controlled processes attempting to perform Git operations.

The implementation MUST document which of these operations are mediated and which are outside Gitbox's control.

Gitbox MUST NOT claim that all host Git operations are protected merely because Gitbox has an active session.

Where practical, authenticated operations SHOULD be brokered without exposing reusable credentials to the calling process.

### 4.5 Recovery Management

Trusted Mode MUST retain Gitbox's recovery capabilities.

TR-REC-001: Recovery MUST operate against the native repository.

TR-REC-002: Gitbox MUST support local recovery checkpoints independently of remote authentication.

TR-REC-003: Recovery data MUST remain available after a Gitbox session ends.

TR-REC-004: Gitbox MUST detect relevant repository changes made outside Gitbox.

TR-REC-005: Gitbox MUST account for external modifications when creating recovery checkpoints.

TR-REC-006: Gitbox MUST NOT silently overwrite or discard changes made by the user's editor or other processes.

TR-REC-007: Gitbox MUST distinguish local recovery data from remotely uploaded backups.

TR-REC-008: Recovery operations MUST account for concurrent modifications and repository lock conditions.

The existing recovery naming, checkpoint, restoration, and user-confirmation requirements continue to apply.

## 5. Session Lifecycle

Trusted Mode MUST have an independent session lifecycle from the native development environment.

A Trusted Mode session MUST NOT require the user's editor or development processes to terminate when Gitbox closes.

The lifecycle SHOULD follow:

1. Start Gitbox.
2. Select or open a repository.
3. Initialize the Gitbox session.
4. Establish authentication and credential-broker state.
5. Inspect repository state.
6. Allow Gitbox Git workflows and external development activity to coexist.
7. Perform recovery and cleanup when the session ends.
8. Destroy ephemeral authentication and session state.

### 5.1 Session cleanup

On normal termination, Gitbox MUST:

- Stop its credential broker.
- Terminate Gitbox-managed processes.
- Remove ephemeral credentials and temporary authentication state.
- Remove temporary sockets and runtime files.
- Preserve the native repository and development environment.
- Preserve required local recovery data.
- Report cleanup failures accurately.

Gitbox MUST NOT:

- Terminate unrelated editor processes.
- Remove the user's repository.
- Remove unrelated temporary files.
- Delete the user's native Git configuration.
- Modify the user's existing credential stores without explicit authorization.

### 5.2 Unexpected termination

Trusted Mode MUST handle unexpected Gitbox termination as far as technically possible.

It SHOULD:

- Identify and clean up orphaned Gitbox-managed processes.
- Remove stale temporary credentials.
- Recover or retain local recovery metadata.
- Detect unfinished Git operations on the next launch.
- Notify the user about incomplete cleanup or recovery actions.

The implementation MUST NOT imply that remote credential revocation is guaranteed following a crash, power loss, or network outage.

## 6. User Interface Requirements

Trusted Mode MUST provide the same primary Gitbox interfaces as the overall product architecture.

Supported interfaces include:

- CLI.
- TUI.
- Local web interface, where implemented.

The interfaces MUST use the shared application service layer.

Trusted Mode MUST NOT require a particular editor or IDE.

The user MUST be able to continue using their existing editor without installing a Gitbox-specific editor integration.

The interface SHOULD make the active operating mode visible.

The user MUST be informed that:

- Their development processes are running outside the sandbox.
- Gitbox is managing Git operations and authentication.
- Host-level execution and filesystem access are not isolated by Trusted Mode.

## 7. Security Requirements and Limitations

Trusted Mode has a narrower security boundary than Isolated Mode.

Its primary security objectives are:

1. Reduce unnecessary exposure of authentication credentials.
2. Provide controlled authenticated Git workflows.
3. Reduce accidental destructive Git operations.
4. Preserve repository recovery data.
5. Keep Gitbox's temporary authentication state disposable.

Trusted Mode MUST NOT claim protection against:

- Malicious processes running as the logged-in user.
- Malicious editors or plugins.
- Malicious repository scripts executed by the host.
- Host administrators.
- Compromised operating systems or kernels.
- Host-level keyloggers or credential theft.
- Direct filesystem modification by host processes.

The implementation MUST document these limitations in the security model and user-facing documentation.

Trusted Mode MUST NOT silently weaken credential protections simply because it does not use a development sandbox.

## 8. Configuration and Mode Selection

Gitbox MUST allow users to select Trusted Mode or Isolated Mode explicitly.

The CLI SHOULD provide an unambiguous mode-selection mechanism.

Illustrative commands:

```
gitbox --mode isolated USER/REPO
gitbox --mode trusted /path/to/repository
```

The final CLI syntax may differ.

Requirements:

- The selected mode MUST be visible in diagnostics and session information.
- The default mode MUST be explicitly documented.
- Gitbox MUST NOT silently switch between modes after a failure.
- A failed Isolated Mode startup MUST NOT automatically fall back to Trusted Mode.
- Mode changes MUST NOT silently move, replace, or delete repository data.
- Mode-specific configuration MUST be validated before session initialization.

## 9. Compatibility Requirements

Trusted Mode MUST work with ordinary native development workflows.

The design SHOULD accommodate:

- Neovim and Vim.
- Visual Studio Code.
- JetBrains IDEs.
- Other editors and IDEs.
- Native terminals.
- Common compilers and build systems.

Gitbox MUST NOT require these applications to be launched by Gitbox.

The implementation SHOULD avoid unnecessary changes to the user's existing Git configuration.

## 10. Testing Requirements

Trusted Mode requires its own test suite while retaining the shared Git service conformance tests.

Testing MUST cover:

Repository operations

- Native repository discovery.
- Concurrent file modifications.
- Concurrent Git operations.
- Repository lock handling.
- External branch changes.
- External commits and working-tree changes.

Credential security

- Credential leakage through environment variables.
- Credential leakage through process arguments.
- Credential exposure through logs.
- Malicious Git hooks.
- Malicious credential helpers.
- External transport helpers.
- Credential cleanup after normal termination.
- Cleanup after abnormal termination.
- Remote revocation failure.

Recovery

- Recovery after unexpected Gitbox termination.
- Recovery with uncommitted modifications.
- Recovery with untracked files.
- Recovery during concurrent external modifications.
- Recovery when remote authentication is unavailable.
- Preservation of native repository contents.

Lifecycle

- Normal shutdown.
- SIGINT and SIGTERM.
- Supervisor failure.
- Orphaned Gitbox-managed processes.
- Stale runtime files.
- Stale authentication state.

Compatibility

- Different native editors.
- Existing Git configurations.
- Repositories with hooks and custom helpers.
- Repositories with ongoing merge or rebase operations.

## 11. Acceptance Criteria

Trusted Mode is considered functionally acceptable when:

1. A user can open an existing native repository without relocating or duplicating it.
2. A user can continue coding in an independently launched editor.
3. Gitbox can inspect repository state and perform supported Git operations.
4. External modifications are detected and handled safely.
5. Gitbox can authenticate without unnecessarily exposing reusable credentials to arbitrary development processes.
6. The Gitbox session can terminate without terminating the user's development environment.
7. Ephemeral Gitbox authentication state is cleaned up after termination.
8. Local recovery data survives Gitbox session termination.
9. Existing Gitbox Git safety workflows remain consistent across both modes.
10. The user is clearly informed of Trusted Mode's security limitations.
11. No automatic downgrade from Isolated Mode to Trusted Mode occurs.
12. Shared Git service conformance tests pass in both modes.

## 12. Implementation and Research Priorities

Trusted Mode introduces several technically significant design challenges.

These MUST be investigated before implementation.

Priority areas:

1. Credential brokerage: Determine how Gitbox can perform authenticated Git operations without exposing reusable credentials to arbitrary host processes.
2. Git execution trust boundary: Determine how hooks, filters, helpers, transports, and signing programs affect credential security.
3. Native repository access: Establish safe handling of concurrent modifications and Git lock files.
4. Namespace architecture: Evaluate whether operating within the logged-in user's namespace offers useful operational benefits without creating misleading security assumptions.
5. Recovery architecture: Determine how to preserve local recovery state while operating directly on the native repository.
6. Session cleanup: Establish reliable ownership and cleanup of Gitbox-managed processes and temporary state.

Each significant architectural choice SHOULD be recorded in an ADR.

Trusted Mode SHOULD be implemented only after the credential-broker design has been reviewed and tested.

## 13. Relationship to Existing SRS

This addendum extends the original Gitbox SRS.

It does not:

- Replace Isolated Mode.
- Remove Bubblewrap as the primary Isolated Mode backend.
- Remove Docker or Podman backend support.
- Change the existing Linux-first development strategy.
- Require GUI editor integrations in v0.1.
- Require Trusted Mode to provide arbitrary process isolation.

Shared Git operations, authentication, recovery, lifecycle safety, and experience-level requirements continue to apply unless this addendum explicitly defines a mode-specific distinction.

## 14. Guiding Principle

Isolated Mode gives users a disposable development environment. Trusted Mode gives users a disposable Git management environment.

The user should be able to choose how much of their development environment Gitbox manages without losing the core Gitbox experience.

Both modes must remain recognizably the same product, with consistent Git workflows, credential protection, recovery capabilities, and user experience.
