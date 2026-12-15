---
status: current
system: executors
requirements:
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-001
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-002
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-003
created: 2026-12-14
owners:
  - kandev
---

# Session environment reload design

## Boundary and requirement mapping

Reload restarts only the ACP agent process inside the session's existing agentctl instance. It
re-resolves the environment, then restores the same provider conversation with the saved token.
The new parts are:

- an applied-environment fingerprint and a stale evaluator;
- a reload coordinator;
- an environment-reloading variant of the existing in-place restart;
- key removal in agentctl configure;
- an agent tool;
- web presentation.

The [decision](../../../decisions/2026-12-14-reload-session-environment-in-place.md) records why
reload restarts in place instead of suspending the runtime or reading secrets at use time.

| Criteria | Design section |
| --- | --- |
| AC-001.1, AC-001.4, AC-001.5, AC-001.10 | [Reload coordinator](#reload-coordinator) |
| AC-001.2, AC-001.3, AC-001.6 | [In-place reload](#in-place-reload), [Executor coverage](#executor-coverage) |
| AC-001.7, AC-001.9, AC-002.2 | [Web presentation](#web-presentation) |
| AC-001.8 | [Security and observability](#security-and-observability) |
| AC-002.1, AC-002.3 to AC-002.5 | [Applied fingerprint](#applied-fingerprint), [Stale evaluation](#stale-evaluation) |
| AC-003.1 to AC-003.4 | [Agent tool and workflow barrier](#agent-tool-and-workflow-barrier) |

## Verified current behavior

- `Executor.resolveLaunchEnvironment` (`internal/orchestrator/executor/task_environment.go`)
  collects managed, executor-profile, and repository `runtimeenv.Definition` values without
  revealing secrets. Lifecycle `Manager.buildEnvForExecution` reveals them through
  `resolveStrictEnvironment` and adds agent-profile defaults.
- `AgentExecution.runtimeEnv` holds the applied map. Agent configure overlays
  (`environmentForPreparedLaunch`) and local terminal shells (`gateway/websocket/terminal_handler.go`)
  read it. Remote terminals inherit agentctl's `cfg.AgentEnv`, which each configure call updates.
- agentctl merges the configure overlay onto `cfg.AgentEnv`, so an overlay cannot remove a key.
  Docker also bakes the launch map into the container process environment.
- `Manager.restartAgentProcess` keeps the agentctl instance, stops only the agent process, and
  starts a new one. It reuses the old environment snapshot and forces `session/new` through
  `initializeACPSessionForRestart`. `SessionManager.InitializeSession` restores a conversation
  when it receives a saved ACP session ID.
- Built-in agents with `SessionConfig.CanRecover=false` are Droid, Gemini, and iFlow. Custom
  ACP agents report `SupportsSessionLoad` or `SupportsSessionResume` at initialize.
- `Manager.SuspendIdle` deletes the standalone instance and restarts remote SSH agentctl. Reload
  therefore does not reuse it.
- Secret updates and workspace slot-binding patches publish no bus event. Agent-profile edits
  from settings send only a WebSocket notification.

## Applied fingerprint

`runtimeenv.Fingerprint` maps each environment key to the identity of the definition that wins
selection: `secret:<id>`, `slot:<workspace>\x00<slot>`, or `literal:<sha256>`. It is computed by
`ComputeFingerprint` with the same tier selection and conflict validation as
`resolveStrictEnvironment`, from definitions only, so it never reveals a secret value. Origin is
not part of the identity: moving a binding between equal-tier sources, or losing an agent-profile
default to a tier-1 binding with the same reference, is not a change. Managed runtime values and
indexed `GIT_CONFIG_*` entries are excluded.

Lifecycle builds both the applied and the current fingerprint from one function,
`configuredEnvironmentDefinitions`: repository bindings, the executor profile, and the
agent-profile fill-missing entries for the execution. It captures the applied fingerprint at
launch and after a successful reload. The fingerprint lives on `AgentExecution` in memory only.
An execution reconstructed after a backend restart, or one whose capture failed, has an unknown
fingerprint until its next reload.

Secret value changes do not alter an identity. `secrets.Service` therefore notifies an observer
after a successful update or delete. The orchestrator passes `runtimeenv.SecretReference(id)` to
`Manager.MarkEnvironmentReferencesChanged`, which records the referencing keys as changed on each
live execution whose applied fingerprint uses that secret. The mark lasts until the next reload.
Restoring a previous value does not clear it, because Kandev keeps no value revision.

A workspace shared-secret slot keeps the same identity when its target changes. At capture,
lifecycle therefore records, for each slot-sourced key, the slot reference in the task workspace
and the secret the slot then pointed at. It resolves the slot with the launch authority and reads
references only. Marking matches these references as well as the fingerprint identity. The task
service notifies an observer after a slot binding patch commits, and the orchestrator marks the
patched slot references. A secret value change reaches slot-bound keys through the recorded target.

## Stale evaluation

`Manager.EnvironmentStatus(sessionID)` evaluates the live execution for a session. It rebuilds
the current fingerprint and diffs it against the applied one: `added` (current only), `removed`
(applied only), or `changed` (identity differs, or the key was marked changed). Result:

- `invalid`, with the sanitized conflict message, when current bindings conflict;
- `unknown` when the applied fingerprint is unknown or current configuration cannot be read;
- otherwise `stale` or `current`.

A deleted or unauthorized secret is marked `changed` through the observer. Its sanitized error
appears when reload preflight resolves the value.

The orchestrator refreshes projections on:

- `repository.updated`, `executor.profile.updated`, and `agent_profile.updated` bus events, by
  evaluating every live execution;
- the secrets and slot-binding change observers, by evaluating only the sessions they marked;
- the 30-second idle-reaper tick, which also catches edits that publish no bus event, such as
  agent-profile settings edits;
- launch, resume, and reload completion.

Evaluation does no provider I/O and reveals no value. Live execution counts are bounded by
runtime admission.

Publish `session.environment_status` only when a session's projection changes. Add an
`environment` field with the same projection to `TaskSessionStatusResponse`. The projection
contains:

- `status`;
- `changes`, as key and kind;
- `error`;
- `reload`: mode (`restore`, `new_conversation`, or `unavailable`), unavailable reason, pending
  origin, and last result.

## Reload coordinator

`Service.RequestEnvironmentReload(ctx, sessionID, origin, acceptNewConversation)` in the
orchestrator takes origin `user` or `agent` and authorizes through `authorizeSessionControl`, the
boundary `session.stop` uses. The WebSocket action is `session.reload_environment` with
`session_id` and `accept_new_conversation`.

Lifecycle `EnvironmentReloadModeForSession` reports the mode:

- `restore` when the session has a live non-passthrough task execution, the agent declares
  `NativeSessionResume` and `SupportsRecovery()`, and the execution has an ACP session ID;
- `new_conversation` for the remaining live non-passthrough task executions;
- `unavailable` otherwise.

`new_conversation` requires `acceptNewConversation` from a `user` origin. Otherwise the request
fails with `confirmation_required`, or `agent_cannot_restore` for an agent origin.

The orchestrator keeps one in-memory request per session. Repeated requests coalesce their
origins, and a request made while an attempt runs stays pending for the next settle point. The
requester's identity is kept with the request and restored on the attempt context.

An attempt runs:

- on request, on a worker owned by the coordinator and joined by `Service.Stop`;
- when a `task_session.state_changed` event reports `WAITING_FOR_INPUT`;
- on each 30-second idle-reaper tick, as the retry fallback.

Admission follows the lifecycle-before-queue lock order. The attempt tries the session lifecycle
lock, then, under prompt admission, requires `WAITING_FOR_INPUT`, no context reset in progress,
and no work reported by `sessionHasKnownIdleWork`. That covers active turns, clarifications,
permissions, background work, and queued messages. A busy session stays pending.

An admitted attempt sets the session `STARTING`, runs the reload, and returns it to
`WAITING_FOR_INPUT`:

- `restore` holds the lifecycle lock and the context-reset event fence, so boot and session
  events from the restarted agent do not trigger workflow or prompt handling.
- `new_conversation` releases the lifecycle lock and runs through the context-reset path with the
  reload as its provider operation. That path fences events, quiesces turns, and settles the
  native conversation identity and resume token. A context-reset message is added on success.

The coordinator records the last result per session with its mode, changed keys, and a stable
failure code: `conflict`, `secret_unavailable`, `agentctl_upgrade_required`, `restore_failed`,
`confirmation_required`, `unavailable`, or `reload_failed`. Failure messages are fixed strings,
except a conflict, whose message names keys only. Pending requests and results are not
persisted.

## In-place reload

`Manager.ReloadAgentEnvironment(ctx, sessionID, mode)` follows `RestartAgentProcess`. It admits
the executor prompt, holds the execution's remote-instance lifecycle lock, and holds
`acquireContextResetExclusive`.

1. **Preflight.** Rebuild the configured definitions and fingerprint. Resolve the execution's
   environment through `prepareExecutionEnvironment`, the path a prepared workspace launch uses.
   The new snapshot is the old snapshot, minus configured keys that are no longer bound, plus the
   resolved values. Values the launch supplied outside configured bindings are kept. Keys removed
   from the fingerprint and absent from the resolved values are the unset keys. When there are
   unset keys, the agentctl instance must report `agent-unset-env-v1`; otherwise the reload fails
   with `agentctl_upgrade_required`. Any failure returns before anything stops.
2. **Apply snapshot.** Replace `runtimeEnv` and record the pending unset keys, so the Copilot
   preflight, the configure overlay, and new local terminals read the new map.
3. **Restart.** Reuse `restartAgentProcess` with options. It validates the replacement command,
   closes the agent streams, stops only the agent process, configures with the new overlay and
   `unset_env`, starts the agent, and sets up MCP. In `restore` mode
   `initializeACPSessionForRestart` calls `InitializeSession` with the saved ACP session ID and
   does not publish `AgentContextReset`. In `new_conversation` mode it calls `session/new` and
   publishes `AgentContextReset`. Model, mode, and configuration options are reapplied in both
   modes, and the runtime row is upserted when the agent is ready.
4. **Record.** On success, set the applied fingerprint and slot references.

If the restart fails before the agent stops, the previous snapshot is restored. A restore failure
after the stop keeps the saved ACP session ID on the execution, never retries with
`session/new`, and returns `restore_failed`. The Restart session action can then restore the
conversation.

agentctl accepts `unset_env` on the configure request and advertises `agent-unset-env-v1`. The
process manager removes those keys from the instance's accumulated environment before it merges
the overlay. Later terminal shells and agent processes then omit them. A removed key is absent
even when the host process environment has the same name. That host value returns only on a
fresh launch.

## Executor coverage

The agentctl instance, container, sandbox, worktree, and workspace processes survive on every
executor. One mechanism covers all of them: the configure overlay plus `unset_env`, both applied
by agentctl inside the instance. No executor backend takes part in a reload.

| Executor | Base env source | New and changed keys | Removed keys |
| --- | --- | --- | --- |
| Local, Worktree | agentctl process env | overlay; local terminals read `runtimeEnv` | `unset_env` |
| SSH | filtered remote instance env | overlay | `unset_env` |
| Docker, Remote Docker | container env baked at create | overlay | `unset_env` removes baked value |
| Sprites | sandbox instance env | overlay | `unset_env` |
| Remote plugin | plugin instance env | overlay | `unset_env` |

Evidence: the agentctl configure handler test proves removal from an accumulated base, including
a baked value, and the lifecycle reload test proves the configure request carries the overlay and
removals through the shared agentctl client.

Open terminal shells, local or remote, keep their process environment.

## Agent tool and workflow barrier

Register `reload_environment_kandev` in `internal/mcp/server/core_registration.go` on the Kanban
task surface. Add it to `PackageCore` in `internal/mcp/profile/builtin_catalog.go`. It has no
parameters. Its handler sends `mcp.reload_environment` over the agentctl backend channel. The
backend handler resolves the calling session and evaluates staleness and mode synchronously:

- `current`: return the no-change text and schedule nothing;
- mode not `restore`: return the reason;
- otherwise: call `RequestEnvironmentReload` with origin `agent` and return the after-turn text.

Add `turnCompleteBlockedByEnvironmentReload` beside `turnCompleteBlockedByUserInput` at every
turn-complete entrypoint. While an agent-origin request is pending, it defers transitions and
keeps any pending step signal for the next turn completion. The coordinator runs immediately
after the barrier. After success or failure, it delivers one Kandev-authored prompt with the
changed keys or the sanitized error through the existing queued-message path. Delivery resumes
the agent, and that turn's completion follows normal workflow rules. A user-origin request adds
no barrier and no prompt. Every coordinator exit path releases the barrier.

## Web presentation

Read the `environment` projection from session status into the session store. Update it from
`session.environment_status`. Send `session.reload_environment` over WebSocket, with
`accept_new_conversation` set only from the confirmation dialog.

The environment notice sits above the composer for a live session that is `stale` or `invalid`,
or that has a pending or finished reload:

- It lists changed keys with kind badges.
- It shows the primary action or the pending state.
- It states that open terminals keep their environment.
- In `new_conversation` mode, the action is labeled Reload with new conversation and opens a
  confirmation dialog first.
- A dismissed result stays dismissed until the projection changes.

Session menus in `session-tab-menu.tsx` and `mobile-sessions-section.tsx` get the same action. An
unavailable action is disabled with its reason.

On phone:

- the notice wraps the key list and keeps 44px controls inside the existing chat scroll owner;
- the confirmation uses the existing responsive dialog primitive.

All copy uses i18next keys in every locale.

## Security and observability

Fingerprints, events, projections, tool results, and logs carry only:

- key names;
- change kinds;
- sanitized errors.

They never carry values, secret IDs, or definition identities. Identities stay in backend
memory. Literal identities are SHA-256 hashes, and fingerprints are not persisted.

Log reload start and result with session and execution identity, mode, and a bounded failure
stage:

- `busy`;
- `unavailable`;
- `confirmation_required`;
- `preflight_failed`;
- `agentctl_upgrade_required`;
- `stop_failed`;
- `restore_failed`;
- `start_failed`.

## References

- [Requirements](../requirements/session-environment-reload.md)
- [Idle suspension design](idle-runtime-parking.md)
- [Repository secrets ADR](../../../decisions/2026-08-03-scope-and-merge-repository-secrets.md)
- [Plan](../../../plans/session-environment-reload/plan.md)
