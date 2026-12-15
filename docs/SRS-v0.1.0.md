Gitbox

Software Requirements Specification (SRS)

Version: 0.1.0
Status: Draft — Architecture Baseline
Platform: Linux
Primary Language: Go
Primary Sandbox Backend: Bubblewrap
Alternative Backends: Docker, Podman
Project Type: Open-source security-oriented developer utility

---

1. Introduction

1.1 Purpose

Gitbox is a lightweight, disposable development environment designed to provide secure access to GitHub repositories on potentially untrusted Linux machines.

It allows users to authenticate with GitHub, clone repositories, perform development work and push changes without permanently installing credentials, SSH keys or personal configuration on the host machine.

The environment is automatically destroyed when its controlling terminal session terminates.

Repository contents are intentionally preserved on the host filesystem.

Gitbox prioritizes security, portability, minimal host dependencies and deterministic cleanup.

1.2 Product Vision

Provide a portable development workstation that can be initialized on an unfamiliar Linux machine without transferring personal SSH keys, persistent access tokens or development environment configuration.

The intended user experience:

1. Download Gitbox's public bootstrap repository.
2. Initialize Gitbox without authenticating to GitHub.
3. Authenticate using GitHub device authorization.
4. Complete any required GitHub password and email OTP/2FA challenges on the trusted device.
5. Initialize a repository workspace.
6. Enter an isolated development environment.
7. Work normally with Git and development tools.
8. Exit or close the terminal.
9. Destroy all temporary environment and authentication state.

1.3 Terminology

Term| Definition
Host| Physical or virtual Linux machine running Gitbox
Workspace| Persistent repository directory on the host
Sandbox| Isolated execution environment
Session| Complete lifetime of a Gitbox execution
Broker| Privileged-within-session component responsible for sensitive authentication operations
Backend| Technology implementing sandbox isolation
Bootstrap| Initial unauthenticated installation and startup process
Ephemeral state| Data that must not survive session termination
Persistent state| Explicitly permitted data that survives termination

---

2. Goals and Non-Goals

2.1 Primary Goals

- Provide a disposable development environment.
- Require no SSH private keys on the host.
- Support password and OTP-based GitHub authentication through the trusted device/browser.
- Support GitHub device authorization.
- Avoid persistent GitHub credentials on the host.
- Preserve repository working copies.
- Isolate potentially malicious repository code.
- Terminate all sandbox processes on session exit.
- Destroy temporary authentication and filesystem state.
- Operate without root privileges where supported.
- Support multiple sandbox backends through a common interface.
- Fail closed when security requirements cannot be satisfied.

2.2 Secondary Goals

- Support multiple repositories.
- Support configurable development toolchains.
- Support reproducible environments.
- Provide diagnostic and security verification commands.
- Support future Git providers through an extensible authentication interface.

2.3 Non-Goals

The initial product will not:

- Provide a complete virtual machine.
- Protect against a compromised host kernel.
- Protect credentials from a malicious host administrator.
- Guarantee secure deletion from SSDs, swap, hibernation or host backups.
- Provide a graphical IDE.
- Automatically synchronize arbitrary host configuration.
- Provide unrestricted access to the host filesystem.
- Guarantee that every Linux distribution supports every backend.
- Prevent a user from deliberately copying project data outside the workspace.

---

3. Target Environment

3.1 Initial Platform

Ubuntu/Debian Linux will be the initial supported environment.

The architecture should remain distribution-independent wherever practical.

3.2 Runtime Requirements

Component| Requirement
Architecture| x86_64 initially; ARM64 planned
Kernel| Linux with required namespace support
User namespaces| Required for rootless Bubblewrap
PID namespaces| Required
Mount namespaces| Required
Filesystem namespaces| Required
Network isolation| Required
cgroups| Required for the strict resource-controlled profile
Go runtime| Not required on the host for prebuilt releases
Bubblewrap| Required for primary backend
Docker| Optional
Podman| Optional

Gitbox must inspect actual host capabilities rather than assuming that a particular distribution or kernel version provides them.

Unsupported capabilities must be reported explicitly.

---

4. System Architecture

4.1 High-Level Architecture

                 User
                  |
                  v
            Gitbox CLI
                  |
                  v
           Session Manager
                  |
       +----------+----------+
       |                     |
       v                     v
 Authentication         Workspace
 Manager                 Manager
       |                     |
       v                     |
 Authentication Broker      |
       |                     |
       +----------+----------+
                  |
                  v
           Backend Interface
                  |
       +----------+----------+
       |          |          |
       v          v          v
   Bubblewrap   Docker    Podman
       |          |          |
       +----------+----------+
                  |
                  v
          Isolated Workspace

4.2 Core Components

A. CLI

Responsible for:

- Argument parsing.
- Configuration loading.
- Backend selection.
- Host capability inspection.
- Session initialization.
- User interaction.
- Diagnostic output.

B. Session Manager

Responsible for:

- Session creation.
- Session state transitions.
- Component lifecycle.
- Terminal monitoring.
- Signal handling.
- Cleanup orchestration.

C. Authentication Manager

Responsible for:

- GitHub OAuth device authorization.
- Token lifecycle.
- Repository authorization.
- Authentication broker initialization.
- Credential revocation attempts.

D. Authentication Broker

Responsible for:

- Keeping OAuth credentials outside the untrusted development environment.
- Performing controlled GitHub authentication operations.
- Exposing a restricted operation interface.
- Preventing arbitrary processes from retrieving raw credentials.

The broker must not expose credentials through environment variables, command-line arguments, filesystem mounts or shell-accessible configuration.

E. Workspace Manager

Responsible for:

- Repository initialization.
- Clone and checkout operations.
- Workspace validation.
- Mount preparation.
- Persistence management.

F. Backend Manager

Responsible for:

- Backend discovery.
- Backend initialization.
- Security configuration.
- Sandbox execution.
- Process termination.
- Backend-specific cleanup.

G. Security Verifier

Responsible for validating that the selected backend actually satisfies the configured security contract.

Security verification must occur before untrusted processes are launched.

---

5. Backend Requirements

5.1 Backend Interface

All backends must implement a common conceptual interface.

type Backend interface {
    Detect(ctx context.Context) error

    Capabilities(ctx context.Context) (Capabilities, error)

    Prepare(ctx context.Context, cfg SessionConfig) error

    Start(ctx context.Context, cfg SessionConfig) error

    Verify(ctx context.Context) error

    Terminate(ctx context.Context) error

    Cleanup(ctx context.Context) error
}

The exact API may evolve during implementation.

Backend-specific logic must not leak into the CLI or session manager.

5.2 Bubblewrap Backend

Bubblewrap is the primary backend.

Requirements:

- Operate without root privileges.
- Use user namespaces.
- Use mount namespaces.
- Use PID namespaces.
- Use network namespaces.
- Construct a minimal sandbox filesystem.
- Mount runtime binaries read-only.
- Mount workspace read/write.
- Use tmpfs for ephemeral directories.
- Prevent access to the host home directory.
- Prevent access to host credential stores.
- Expose only necessary devices.
- Provide isolated "/proc" and "/dev".
- Prevent privilege escalation.
- Enforce process lifecycle management.

The backend must not assume that Bubblewrap itself provides network allowlisting, resource limits or complete process supervision. These must be implemented and independently verified.

5.3 Docker Backend

Available through:

gitbox --docker

Requirements:

- Rootless Docker only.
- No privileged containers.
- Drop all unnecessary capabilities.
- Read-only root filesystem.
- PID limits.
- Memory limits.
- CPU limits.
- Restricted network.
- No host PID namespace.
- No host IPC namespace.
- No Docker socket mounted inside the container.
- No host home-directory mount.
- No SSH agent forwarding.
- Explicit workspace mount.
- Automatic container removal.

Docker daemon access must not be treated as harmless. Membership in the Docker group can effectively grant host-root-equivalent privileges. Gitbox must not use a rootful Docker daemon as an automatic fallback.

5.4 Podman Backend

Available through:

gitbox --podman

Requirements:

- Rootless execution.
- No privileged containers.
- Drop unnecessary capabilities.
- Read-only root filesystem.
- PID, memory and CPU limits.
- Network isolation.
- No host home mount.
- No credential-store mounts.
- Explicit workspace mount.
- Automatic container removal.
- Process cleanup verification.

5.5 Backend Selection

Supported commands:

gitbox
gitbox USER/REPO

gitbox --docker
gitbox --docker USER/REPO

gitbox --podman
gitbox --podman USER/REPO

gitbox --backend auto USER/REPO

Default backend: Bubblewrap.

Automatic backend selection:

1. Bubblewrap.
2. Rootless Podman.
3. Rootless Docker.

The selector may only choose a backend that satisfies the complete requested security profile.

Explicit backend selection must never silently change to another backend.

---

6. Security Requirements

6.1 Security Philosophy

Gitbox must follow a fail-closed security model.

A missing security capability must result in a clear startup failure.

No backend may silently downgrade filesystem, process, network, credential or resource isolation.

6.2 Filesystem Isolation

The sandbox must expose only explicitly approved filesystem locations.

Default filesystem layout:

/
├── usr/              Read-only runtime
├── bin/              Read-only runtime
├── lib/              Read-only runtime
├── etc/              Minimal generated configuration
├── proc/             Isolated procfs
├── dev/              Minimal device filesystem
├── tmp/              Ephemeral tmpfs
├── run/              Ephemeral tmpfs
├── home/gitbox/      Ephemeral tmpfs
└── workspace/        Persistent repository

Requirements:

- Host home directory must not be accessible.
- Host SSH directory must not be accessible.
- Host Git configuration must not be inherited.
- Host credential stores must not be accessible.
- Host shell configuration must not be inherited.
- Host runtime sockets must not be accessible.
- Host environment variables must not be inherited wholesale.
- Workspace must be the only persistent writable mount by default.

The filesystem verifier must inspect actual mounts, not merely the requested mount configuration.

6.3 Process Isolation

Requirements:

- Separate PID namespace.
- Separate user namespace where supported.
- Separate mount namespace.
- No visibility into unrelated host processes.
- No host process signaling.
- No inherited host file descriptors.
- No inherited host agent sockets.
- No unrestricted ptrace access.
- No unnecessary capabilities.
- No privilege escalation.

All sandbox processes must belong to a managed session process group or cgroup.

6.4 Network Isolation

The default network policy is deny-all.

Gitbox must provide a controlled network path for approved operations.

The initial intended allowlist includes:

- GitHub authentication endpoints.
- GitHub API.
- GitHub repository transport.
- Explicitly configured package registries.

Requirements:

- Block access to host network services.
- Block access to loopback services on the host.
- Block unintended LAN access.
- Prevent direct DNS bypass.
- Prevent unauthorized outbound connections.
- Prevent direct network access when the controlled proxy is unavailable.
- Verify network policy before starting the development shell.

A network namespace alone is insufficient to implement outbound filtering. The network backend must use an independently enforced filtering mechanism or controlled proxy.

6.5 Credential Isolation

This is a critical security requirement.

Raw GitHub credentials must never be mounted into the general-purpose development sandbox.

The authentication broker must operate outside the untrusted workload's security domain.

Requirements:

- OAuth credentials stored only in ephemeral storage.
- No token in process arguments.
- No token in shell environment.
- No token in shell history.
- No token in persistent Git configuration.
- No token exposed through a general-purpose credential helper.
- No unrestricted broker API.
- No arbitrary shell execution by the broker.
- No credential retrieval by sandbox processes.

The broker must provide controlled Git operations while preserving normal developer workflows as far as technically possible.

Git operations involving hooks, filters, external helpers, custom transports or signing programs require particular scrutiny because they can execute arbitrary code.

The implementation must establish a tested boundary that prevents such execution from gaining access to broker credentials.

6.6 Authentication

GitHub authentication must use OAuth device authorization.

Expected flow:

1. Start Gitbox.
2. Initialize temporary authentication state.
3. Request a GitHub device authorization code.
4. Display the verification URL and code.
5. User opens the URL on their trusted phone.
6. User authenticates with GitHub.
7. User completes password and OTP/2FA challenges where applicable.
8. User approves the authorization.
9. Gitbox receives authorization through the device flow.
10. Session proceeds.

Gitbox must never ask users to type their GitHub password or OTP into the lab machine's shell.

Requirements:

- Prefer expiring OAuth credentials where supported.
- Request minimum required permissions.
- Avoid broad account-wide authorization where repository-scoped access is available.
- Support authentication cancellation.
- Handle expiration and revocation.
- Avoid logging authorization responses.
- Attempt revocation during cleanup.

Remote revocation is best-effort because network availability cannot be guaranteed during shutdown.

6.7 Resource Isolation

Configurable resource limits:

Resource| Initial default
Memory| 2 GiB
CPU| 2 logical CPUs
Processes| 256
Temporary filesystem| 512 MiB
Workspace| User-configurable
Open files| Configurable
Execution timeout| Optional

Limits must be enforced through actual kernel or backend mechanisms.

If mandatory limits cannot be enforced, strict mode must refuse to start.

6.8 Device Isolation

Default policy:

- No GPU access.
- No raw block devices.
- No host device passthrough.
- No arbitrary USB access.
- Only explicitly required pseudo-devices.

Device passthrough may be introduced as a separately reviewed capability in a future release.

---

7. Workspace Management

7.1 Workspace Persistence

Repository working copies must survive session termination.

Default location:

~/gitbox/workspaces/

Example:

~/gitbox/workspaces/
└── course-management-api/

The workspace manager must:

- Create missing workspace directories.
- Validate ownership and permissions.
- Prevent path traversal.
- Prevent accidental mounting of arbitrary host paths.
- Detect existing repositories.
- Support cloning and reopening.
- Preserve uncommitted changes.
- Preserve Git metadata.
- Never automatically delete workspaces during ordinary session cleanup.

7.2 Repository Initialization

Supported usage:

gitbox USER/REPO

Expected behavior:

- Validate repository identifier.
- Authenticate.
- Clone if absent.
- Reuse an existing valid workspace if present.
- Detect repository conflicts.
- Enter the sandbox.

7.3 Workspace Cleanup

Normal session termination must never delete repository contents.

Explicit destruction:

gitbox --destroy USER/REPO

Destruction must require confirmation and must never run implicitly.

---

8. Lifecycle Management

8.1 Session States

INITIALIZING
     |
     v
PREFLIGHT
     |
     v
AUTHENTICATING
     |
     v
PREPARING
     |
     v
VERIFYING
     |
     v
RUNNING
     |
     v
TERMINATING
     |
     v
CLEANING
     |
     v
DESTROYED

Any failure before RUNNING must trigger cleanup.

8.2 Session Termination Triggers

- Normal shell exit.
- Terminal closure.
- SIGHUP.
- SIGINT.
- SIGTERM.
- Shell crash.
- Backend failure.
- Supervisor failure, where recovery is possible.

8.3 Cleanup Requirements

Cleanup must:

1. Stop accepting new operations.
2. Terminate the sandbox process tree.
3. Verify process termination.
4. Stop the authentication broker.
5. Attempt OAuth revocation.
6. Remove temporary credential files.
7. Destroy temporary filesystems.
8. Remove runtime sockets.
9. Remove session metadata.
10. Verify that no managed processes remain.

A cleanup failure must be reported explicitly.

Gitbox must not claim successful destruction without verification.

8.4 Abrupt Termination

The implementation must account for:

- Terminal closure.
- Shell crashes.
- Supervisor crashes.
- SIGKILL.
- Power loss.
- Kernel shutdown.

Use kernel-managed resource ownership where possible, including cgroups and namespaces.

Temporary credentials must reside in memory-backed storage with restrictive permissions.

The project must document limitations involving swap, hibernation, kernel memory and compromised hosts.

---

9. CLI Requirements

9.1 Core Commands

gitbox
gitbox USER/REPO

gitbox --docker USER/REPO
gitbox --podman USER/REPO
gitbox --backend auto USER/REPO

9.2 Diagnostic Commands

gitbox --check
gitbox --version
gitbox --verbose
gitbox --help

"--check" must inspect host capabilities without creating an authenticated session.

9.3 Configuration

Configuration should support:

- Default backend.
- Workspace root.
- Resource limits.
- Network policy.
- Allowed package registries.
- Session timeout.
- Security profile.
- Optional runtime toolchain.

Persistent configuration must never contain authentication credentials.

---

10. Bootstrap and Distribution

10.1 Public Bootstrap

Gitbox must be installable without GitHub authentication.

The bootstrap mechanism must:

- Retrieve public Gitbox releases.
- Verify release checksums.
- Verify cryptographic signatures where available.
- Avoid executing unverified remote scripts.
- Validate architecture.
- Install into a user-writable location.
- Avoid requiring root privileges.

The public repository's default branch must not be blindly executed by the bootstrap process.

10.2 Runtime Images

Runtime images for Docker and Podman must be reproducible and pinned.

Bubblewrap runtime dependencies must be explicitly defined.

No runtime image should contain personal credentials.

---

11. Logging and Observability

Gitbox must provide useful diagnostics without leaking sensitive information.

Allowed log information:

- Session ID.
- Selected backend.
- Backend capability checks.
- Resource configuration.
- Lifecycle transitions.
- Cleanup results.
- Non-sensitive error information.

Forbidden log information:

- OAuth tokens.
- Device authorization secrets.
- Passwords.
- OTP values.
- Private keys.
- Credential-bearing URLs.
- Authentication response bodies.

Logs must be ephemeral by default.

Persistent diagnostic logging must require explicit user consent.

---

12. Testing Requirements

12.1 Unit Testing

Test:

- CLI parsing.
- Configuration validation.
- Backend selection.
- Session transitions.
- Workspace validation.
- Authentication state management.
- Cleanup orchestration.

12.2 Integration Testing

Test:

- Bubblewrap initialization.
- Docker initialization.
- Podman initialization.
- Repository cloning.
- Commit and push.
- Workspace persistence.
- Temporary filesystem cleanup.
- Network policy enforcement.

12.3 Adversarial Security Testing

The test suite must attempt:

- Reading "/etc/shadow".
- Reading host SSH keys.
- Reading host Git credentials.
- Accessing host home directories.
- Enumerating host processes.
- Signaling host processes.
- Accessing host runtime sockets.
- Accessing host loopback services.
- Reaching unauthorized LAN services.
- Bypassing DNS restrictions.
- Exceeding memory limits.
- Exceeding process limits.
- Spawning detached processes.
- Surviving terminal closure.
- Reading authentication broker memory or files.
- Triggering malicious Git hooks and external helpers.

All tests must execute in disposable, dedicated test environments.

12.4 Backend Conformance

Every backend must pass the same security conformance suite.

A backend must not be considered supported merely because it can launch a shell.

---

13. Acceptance Criteria

Gitbox v0.1 is acceptable when:

1. It installs without root privileges on supported hosts.
2. It launches a Bubblewrap sandbox.
3. The sandbox cannot access arbitrary host files.
4. The sandbox cannot access host credentials.
5. The sandbox cannot access unrelated host processes.
6. The sandbox has enforced network restrictions.
7. Mandatory resource limits are active.
8. The repository remains writable and persistent.
9. GitHub device authentication works.
10. Raw authentication credentials remain inaccessible to untrusted project processes.
11. Normal Git operations work through the controlled authentication mechanism.
12. Closing the controlling terminal terminates the entire session.
13. Temporary authentication and filesystem state are destroyed.
14. No managed child processes survive.
15. Failed security checks prevent execution.
16. No automatic fallback weakens security.
17. The security conformance suite passes.

---

14. Development Roadmap

Phase 0 — Research and Threat Modeling

- Define security boundaries.
- Validate Bubblewrap capabilities.
- Research GitHub OAuth device flow.
- Design authentication broker.
- Establish supported kernel requirements.
- Document limitations.

Deliverable: Architecture and threat model.

Phase 1 — CLI and Host Preflight

- Go project initialization.
- CLI framework.
- Configuration.
- Host capability detection.
- Dependency checks.
- Security profile validation.

Deliverable: Functional preflight utility.

Phase 2 — Bubblewrap MVP

- Namespace setup.
- Filesystem isolation.
- User isolation.
- Workspace mounting.
- Temporary filesystem.
- Minimal runtime.

Deliverable: Working isolated shell.

Phase 3 — Lifecycle Supervision

- Session supervisor.
- Process management.
- Signal handling.
- Terminal closure detection.
- Cleanup.
- Failure recovery.

Deliverable: Disposable sandbox.

Phase 4 — Network and Resource Controls

- Network namespace.
- Controlled egress.
- DNS enforcement.
- cgroups integration.
- Resource limits.
- Security verification.

Deliverable: Hardened execution environment.

Phase 5 — Authentication

- GitHub device flow.
- OAuth credential lifecycle.
- Authentication broker.
- Restricted Git operations.
- Credential isolation tests.

Deliverable: Authenticated development environment.

Phase 6 — Alternative Backends

- Docker backend.
- Podman backend.
- Shared backend interface.
- Security conformance testing.

Deliverable: Multi-backend Gitbox.

Phase 7 — Release and Hardening

- Public bootstrap.
- Signed releases.
- Documentation.
- Security audit.
- Adversarial testing.
- Release automation.

Deliverable: Gitbox v1.0.

---

15. Security Assumptions and Limitations

Gitbox assumes that:

- The Linux kernel is not compromised.
- The host administrator is not actively malicious.
- Required kernel isolation features function correctly.
- The user controls the trusted device used for authentication.
- GitHub's authentication infrastructure is trustworthy.

Gitbox does not guarantee protection against:

- Kernel vulnerabilities.
- Malicious host administrators.
- Host keyloggers or screen capture.
- Hardware-level attacks.
- Physical attacks.
- Host swap or hibernation persistence.
- Compromised upstream dependencies.

Security must be evaluated against the actual host environment and backend configuration.

---

16. Design Principles

The following principles govern all implementation decisions:

1. Fail closed: Never silently weaken isolation.
2. Least privilege: Give each component only the access it requires.
3. Ephemeral by default: Temporary state must not survive a session.
4. Explicit persistence: Only approved workspace data persists.
5. No credential exposure: Arbitrary development processes must never receive raw authentication credentials.
6. Backend independence: Security contracts must remain consistent across backends.
7. Verifiable isolation: Requested security settings must be independently checked.
8. Minimal host footprint: Avoid permanent installation or configuration changes.
9. Reproducibility: Identical configurations should produce equivalent environments.
10. Honest guarantees: Never claim security properties that have not been tested.

---

17. Initial Release Definition

Gitbox v0.1.0 — Bubblewrap Disposable Workspace

The first release will provide:

- Linux-only support.
- Ubuntu/Debian initial compatibility.
- Go-based CLI.
- Bubblewrap backend.
- Rootless operation.
- Isolated filesystem and process namespaces.
- Persistent repository workspace.
- Ephemeral home and temporary storage.
- Network isolation with enforced egress policy.
- Resource limits.
- Session supervision.
- Terminal-exit cleanup.
- Host capability verification.

GitHub authentication and the separate credential broker will be implemented only after the isolation and lifecycle foundations have passed their security tests.

Docker and Podman will follow as additional backends.

Release philosophy: A smaller environment with verifiable isolation is preferable to a feature-rich environment with unverified security guarantees.

---

End of Specification

Document status: Draft 0.1.0
Next milestone: Threat Model and Technical Design Document (TDD)
