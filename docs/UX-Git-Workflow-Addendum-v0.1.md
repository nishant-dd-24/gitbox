Gitbox — User Experience & Git Workflow Requirements

Document: Product Requirements Addendum
Version: 0.1
Status: Proposed
Scope: User Experience, Git Workflow Management, Recovery and Safety

---

1. Product Philosophy

Gitbox aims to make secure, isolated development environments accessible to users regardless of their technical experience.

The application must hide unnecessary implementation complexity without removing user control.

Core principles

1. Beginners should be able to use Gitbox without understanding Git internals.
2. Advanced users should have access to common development and repository management operations.
3. Experts should have detailed control over Gitbox configuration and internal mechanisms.
4. All experience levels must retain the same underlying security guarantees.
5. Dangerous operations must communicate their consequences before execution.
6. Users must never lose work silently.
7. Gitbox must complement existing editors and IDEs rather than compete with them.

---

2. Experience Levels

Gitbox must provide three experience levels selectable during initial setup.

The selected experience level must be configurable later without reinstalling Gitbox.

2.1 Beginner

Objective: Enable users with little or no Git knowledge to work with repositories comfortably.

Interface:

- GUI where available.
- TUI as an alternative.
- Guided workflows.
- Contextual explanations.
- Simplified terminology.

Available operations:

- Open an existing project.
- Clone a repository.
- View modified and new files.
- Save a checkpoint (commit).
- Upload changes (push).
- Download latest changes (pull).
- Create a separate work area (branch).
- Combine work (merge).
- View recent activity.
- Undo changes.
- Revert previous commits.
- Recover previous sessions.
- Resolve basic merge conflicts through guided workflows.

Git terminology must remain accessible through optional explanations.

2.2 Advanced

Objective: Provide greater control without requiring users to interact with every internal subsystem manually.

Interface:

- Enhanced TUI.
- GUI with advanced controls.
- CLI access.
- Detailed Git information.

Additional capabilities:

- Branch management.
- Commit history.
- Visual diffs.
- Commit amendments.
- Interactive staging.
- Cherry-picking.
- Rebase workflows.
- Reset operations.
- Force push with appropriate safeguards.
- Recovery branch management.
- Backend selection.
- Resource limit configuration.
- Network policy configuration.
- Workspace management.
- Session diagnostics.

2.3 Expert

Objective: Expose the underlying system and allow detailed customization.

Interface:

- Full CLI.
- Configuration files.
- Detailed diagnostics.
- Optional GUI/TUI inspection.

Additional capabilities:

- Namespace configuration.
- Mount configuration.
- Filesystem policies.
- Network isolation configuration.
- cgroups and resource limits.
- Authentication broker diagnostics.
- Backend security configuration.
- Session lifecycle inspection.
- Detailed logs.
- Security verification.
- Advanced Git operations.
- Explicitly controlled destructive operations.

Expert mode must not automatically disable security restrictions.

---

3. Progressive Disclosure

Gitbox must implement progressive disclosure.

Users should initially see only the operations relevant to their selected experience level.

Advanced functionality must remain discoverable without overwhelming beginners.

Experience level is a presentation preference, not a security profile.

Users must be able to access contextual explanations of technical operations.

---

4. GUI and TUI Requirements

4.1 General

Gitbox must provide a lightweight interface for common repository operations.

The interface must not attempt to replicate a full IDE.

The application should focus on:

- Repository management.
- Git operations.
- Session management.
- Recovery.
- Authentication status.
- Environment status.

4.2 GUI

The GUI should provide:

- Project overview.
- Current branch information.
- Modified and untracked file listing.
- Commit interface.
- Push and pull controls.
- Branch management.
- Commit history.
- Diff viewer.
- Recovery notifications.
- Merge conflict assistance.
- Environment status.
- Session termination.

4.3 TUI

The TUI must provide equivalent core functionality where practical.

It must remain usable in terminal-only environments.

The TUI must not require a graphical display server.

4.4 External Editor Integration

Gitbox must not implement its own code editor.

It should support launching external editors such as:

- Neovim.
- Vim.
- VS Code.
- IntelliJ IDEA.
- Other user-configured editors.

Editor integration must respect sandbox filesystem and process isolation boundaries.

---

5. Beginner-Friendly Git Operations

Gitbox must map common user intentions to appropriate Git operations.

User-facing operation| Underlying Git operation
Save a checkpoint| Commit
Upload changes| Push
Get latest changes| Pull
Create a separate work area| Branch
Combine work| Merge
See what changed| Diff
Restore a previous version| Checkout or recovery
Undo a published change| Revert
Return to an earlier state| Reset

The underlying technical operation must be accessible through optional explanations.

5.1 Commit

Requirements:

- Display modified and untracked files.
- Allow users to select files for inclusion.
- Provide a commit message field.
- Offer helpful commit message suggestions.
- Preview the changes before committing.
- Explain that a commit creates a saved checkpoint.
- Confirm successful checkpoint creation.

5.2 Push

Requirements:

- Detect whether local commits are ahead of the remote.
- Explain what will be uploaded.
- Detect remote changes before pushing.
- Handle authentication expiration.
- Explain push failures in understandable language.
- Never overwrite remote history silently.

5.3 Pull

Requirements:

- Detect remote changes.
- Show what will be updated.
- Detect potential conflicts.
- Preserve local uncommitted work.
- Offer guided conflict resolution.
- Never silently discard local changes.

5.4 Branch Management

Requirements:

- Create branches through a simplified interface.
- Display the current branch.
- Explain the purpose of separate work areas.
- Support switching branches.
- Warn about uncommitted changes before switching.
- Display local and remote branches.
- Support branch deletion with appropriate safeguards.

---

6. Recovery System

Recovery is a core Gitbox feature.

The system must preserve user work independently of the disposable sandbox lifecycle.

6.1 Persistence Categories

Gitbox must distinguish between:

Category| Persistence
Repository contents| Persistent
Recovery snapshots| Persistent
Recovery metadata| Persistent
OAuth credentials| Ephemeral
Temporary home directory| Ephemeral
Sandbox filesystem| Ephemeral
Session sockets| Ephemeral

6.2 Recovery Snapshots

Gitbox should periodically create local recovery snapshots.

Snapshots must capture:

- Tracked modifications.
- Untracked files, subject to ignore and exclusion policies.
- Relevant workspace metadata.
- Session identification.
- Snapshot timestamps.

Snapshots must remain local until explicitly approved for upload.

Sensitive files and ignored files must not be uploaded automatically.

6.3 Normal Session Termination

When a session terminates normally:

1. Inspect the workspace.
2. Detect uncommitted changes.
3. Ask the user whether to save a checkpoint.
4. Create a recovery snapshot if necessary.
5. Offer to upload the checkpoint.
6. Destroy the temporary environment.

6.4 Unexpected Session Termination

When the controlling terminal closes unexpectedly:

1. Detect terminal disconnection.
2. Stop accepting new sandbox operations.
3. Terminate the sandbox process tree.
4. Inspect the workspace for changes.
5. Create a recovery checkpoint where possible.
6. Attempt to upload through the authentication broker if authorized and safe.
7. Destroy temporary session state.

If remote upload fails, local recovery data must remain intact.

6.5 System Crash or Power Loss

Gitbox must not rely exclusively on signal handlers for recovery.

It must maintain persistent local recovery snapshots and sufficient metadata to recover work after:

- Power loss.
- System shutdown.
- Kernel crash.
- Terminal closure.
- Supervisor failure.

Recovery snapshots must be written atomically where possible.

Gitbox must detect incomplete snapshots and reject corrupted recovery data without overwriting valid snapshots.

6.6 Recovery Branches

Gitbox may upload recovered work to automatically generated branches.

Naming convention:

gitbox/recovery/<session-id>

Requirements:

- Never overwrite an existing recovery branch.
- Use unique session identifiers.
- Avoid duplicate commits during repeated cleanup.
- Preserve local recovery data if upload fails.
- Never automatically merge recovery branches into the main branch.
- Never upload unreviewed snapshots containing potentially sensitive data.

6.7 Returning to a Previous Session

When opening a project, Gitbox must check for outstanding recovery sessions.

Example notification:

«We found work from your previous session that wasn't uploaded.

Nothing has been lost.

Would you like to review or restore it?»

Available actions:

- Restore work.
- Review changes.
- Open recovery branch.
- Compare with current project.
- Discard recovery data.

Discarding recovery data must require confirmation.

---

7. Git Undo and Destructive Operations

Gitbox must distinguish between safe undo operations and operations that rewrite or discard history.

7.1 Operation Availability

Operation| Beginner| Advanced| Expert
Undo uncommitted changes| Guided| Direct| Direct
Revert commit| Guided| Direct| Direct
Reset to previous commit| Guided with warnings| Direct| Direct
Delete branch| Confirmation| Direct| Direct
Force push| Protected workflow| Confirmation| Direct with safeguards
Force push with lease| Protected workflow| Available| Available
Amend commit| Guided| Direct| Direct
Interactive rebase| Guided workflow| Available| Full control
Cherry-pick| Guided| Available| Available

7.2 Revert Commit

Gitbox must provide a beginner-friendly revert workflow.

Requirements:

- Display the selected commit.
- Explain what changes it introduced.
- Explain that reverting creates a new commit.
- Preview the resulting changes.
- Detect conflicts.
- Preserve existing project history.
- Confirm successful completion.

Reverting a merge commit requires additional explanation because the parent selection affects the result.

7.3 Reset

Reset operations must distinguish between:

- Soft reset.
- Mixed reset.
- Hard reset.

Beginner mode must explain the consequences in plain language.

Hard reset must never be presented as an ordinary undo operation.

Before executing a destructive reset, Gitbox should create a recovery checkpoint where possible.

7.4 Force Push

Force push must be treated as a potentially destructive operation.

Beginner mode:

- Do not expose ordinary force push as a default action.
- Offer safer alternatives first.
- Explain the impact on remote history.
- Display commits that may be displaced.
- Require explicit confirmation.
- Respect server-side branch protection.

Advanced mode:

- Support force push with lease.
- Display the remote state.
- Explain the consequences.
- Require confirmation.

Expert mode:

- Expose explicit force push operations.
- Display the exact command.
- Show expected effects.
- Respect remote permissions and server-side protection.

"--force-with-lease" should be preferred over ordinary "--force" where appropriate.

It must not be presented as a complete guarantee against history loss.

---

8. Unified Activity History

Gitbox should provide an understandable activity history.

Each activity entry should include:

- Action performed.
- Timestamp.
- Relevant branch.
- Files affected.
- Whether the operation was local or remote.
- Whether the operation can be reversed.
- Available recovery options.

Examples:

- Saved a checkpoint.
- Uploaded changes.
- Created a separate work area.
- Combined two versions.
- Restored previous work.
- Reverted a previous change.

The activity history must not imply that every operation is reversible.

---

9. Contextual Explanations

Gitbox must explain operations using plain language.

Examples:

Merge conflict

«Both versions changed the same part of this file. Gitbox couldn't combine them automatically. Nothing has been lost. Review both versions before deciding which changes to keep.»

Push rejected

«Someone uploaded newer changes before your upload completed. Your local work is safe. Get the latest changes and review them before trying again.»

Force push

«This operation changes the published project history. Other collaborators may lose access to commits that are no longer part of this branch.»

Reset

«This operation moves your project back to an earlier checkpoint. Depending on the option selected, some newer changes may become unavailable. Gitbox will attempt to create a recovery checkpoint first.»

Explanations should be concise, contextual and actionable.

Technical details must remain accessible through an optional details section.

---

10. Safety Requirements

The following requirements apply to every experience level.

1. Never silently discard user changes.
2. Never automatically merge recovery branches.
3. Never automatically overwrite remote branches.
4. Never upload unreviewed recovery snapshots.
5. Never execute destructive operations without appropriate confirmation.
6. Never silently change remote history.
7. Preserve local recovery data when authentication fails.
8. Detect incomplete or corrupted recovery snapshots.
9. Prefer safe alternatives to destructive operations.
10. Explain the consequences of irreversible operations.
11. Provide previews before significant changes.
12. Respect repository permissions and server-side branch protections.

10.1 Recovery Checkpoints

Before destructive operations, Gitbox should create a recovery checkpoint when possible.

If a checkpoint cannot be created, the operation should be blocked when proceeding could cause unrecoverable data loss.

---

11. Configuration

Experience settings should be configurable independently of security settings.

Example:

ui:
  experience: beginner
  interface: auto
  explanations: true

git:
  automatic_checkpoints: true
  recovery_snapshots: true
  automatic_recovery_branch: true
  automatic_merge: false

recovery:
  enabled: true
  snapshot_interval: 60s
  preserve_uncommitted_changes: true
  automatic_remote_upload: false

security:
  profile: strict
  require_verification: true

Configuration values are illustrative and subject to implementation validation.

No persistent configuration may contain authentication credentials.

---

12. Acceptance Criteria

Beginner Experience

- [ ] A beginner can clone and open a public repository without knowing Git commands.
- [ ] A beginner can save a checkpoint.
- [ ] A beginner can upload changes.
- [ ] A beginner can retrieve remote changes.
- [ ] A beginner can create a separate work area.
- [ ] A beginner can revert a previous commit through a guided workflow.
- [ ] A beginner receives understandable merge conflict explanations.
- [ ] A beginner can recover work after unexpected termination.
- [ ] A beginner can inspect changes before destructive operations.
- [ ] A beginner cannot accidentally trigger an unprotected force push through a default action.

Advanced Experience

- [ ] Advanced users can inspect commit history and diffs.
- [ ] Advanced users can manage branches.
- [ ] Advanced users can perform common history operations.
- [ ] Advanced users can inspect recovery branches.
- [ ] Advanced users can customize environment settings.

Expert Experience

- [ ] Experts can inspect detailed Gitbox internals.
- [ ] Experts can configure supported security parameters.
- [ ] Experts can inspect session and backend diagnostics.
- [ ] Experts can access advanced Git operations.

Recovery

- [ ] Local snapshots survive sandbox destruction.
- [ ] Uncommitted work is not silently discarded.
- [ ] Recovery works after normal terminal closure.
- [ ] Recovery works after abnormal termination where the host remains operational.
- [ ] Recovery metadata supports power-loss recovery.
- [ ] Recovery branches never overwrite existing branches.
- [ ] Failed uploads preserve local recovery data.
- [ ] Recovery never automatically merges into the main branch.

Safety

- [ ] Destructive operations display their consequences.
- [ ] Recovery checkpoints are created before applicable destructive operations.
- [ ] Force push receives additional safeguards.
- [ ] Remote history is never rewritten silently.
- [ ] Users can inspect changes before applying them.

---

13. Product Boundary

Gitbox is not an IDE and must not attempt to compete with JetBrains, VS Code or other development environments.

Gitbox owns:

- Environment lifecycle.
- Sandbox management.
- Authentication.
- Repository management.
- Git workflows.
- Recovery.
- Security.
- Development environment configuration.

External applications own:

- Code editing.
- Debugging.
- Code completion.
- Refactoring.
- Language-specific development tooling.

Gitbox should integrate with existing development tools rather than reimplement them.

---

14. Guiding Product Principle

«Gitbox should expose intent and consequences rather than forcing users to understand implementation details.

A beginner should be able to manage a project safely without knowing Git internals.

An advanced developer should be able to work efficiently without unnecessary abstraction.

An expert should be able to inspect and customize the underlying system without bypassing its security guarantees.»

The goal is not to make Gitbox another IDE or Git client. The goal is to make secure, disposable development environments easy for everyone.
