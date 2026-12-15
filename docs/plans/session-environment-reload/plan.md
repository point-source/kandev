---
created: 2026-12-14
status: implemented
requirements:
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-001
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-002
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-003
system_design:
  - ../../specs/executors/system-design/session-environment-reload.md
legacy_specs: []
---

# Implementation Plan: Session environment reload

## Overview

Issue #5890: a running task session cannot pick up secret binding changes without Reset
Environment. This package adds an applied-environment fingerprint and stale marker, and a reload
that restarts only the agent process inside the existing runtime and restores the same
conversation. Agents that cannot restore get an operator-confirmed Reload with new conversation.
The package also adds an agent tool that requests a reload after the turn, and the web notice,
menu, and confirmation.

Order: fingerprint and stale projection first, because reload needs the applied keys to compute
removals and report changes. Reload follows, then the agent tool and workflow barrier, then the
web UI with E2E coverage. Auto-apply is deferred by user decision.

## Scope

### In scope

- Keyed, value-free applied fingerprint, held in backend memory.
- Stale evaluation triggered by repository, executor-profile, agent-profile, and secret changes.
- `environment` session projection and `session.environment_status` event.
- Reload coordinator with a pending queue, a settled gate, and mode selection: `restore`,
  `new_conversation`, or `unavailable`.
- Lifecycle `ReloadAgentEnvironment`: preflight, snapshot swap, in-place agent restart, then a
  conversation restore or a confirmed new conversation.
- agentctl configure `unset_env`, which removes unbound keys on every executor.
- `reload_environment_kandev` tool, the turn-complete barrier, and the continuation message.
- Desktop and phone notice, menu items, new-conversation confirmation, i18n, public docs, and E2E.

### Out of scope

- Workspace auto-apply setting.
- Passthrough agents, taskless runs, and idle-suspended sessions.
- Passing earlier conversation content into a new conversation.
- Persisting pending requests across backend restart.
- A secret value-revision column. Name-only edits can mark a session stale.

## Technical approach

- **Fingerprint** (`internal/agent/runtime/environment`): `Fingerprint`, `ComputeFingerprint`,
  `DiffFingerprints`, and `RemovedKeys`, keyed by definition identity. Lifecycle captures the
  applied fingerprint at launch and after reload, in memory only, with slot references resolved
  under launch authority. A reconstructed execution reports `unknown`. No schema change.
- **Change sources:** `secrets.Service` and the task service notify observers after a secret
  update or delete and after a slot-binding patch. Bus events `repository.updated`,
  `executor.profile.updated`, and `agent_profile.updated`, plus the 30-second idle-reaper tick,
  trigger a refresh of every live session.
- **Stale evaluator:** lifecycle `EnvironmentStatus` rebuilds definitions with
  `configuredEnvironmentDefinitions` without revealing values. The orchestrator publishes
  `session.environment_status` when a projection changes and adds
  `TaskSessionStatusResponse.Environment`.
- **Reload coordinator** (`internal/orchestrator`): `RequestEnvironmentReload` and the WS action
  `session.reload_environment` with `accept_new_conversation`. Run at settle: the session
  lifecycle lock, then `withSessionPromptAdmission` with `sessionHasKnownIdleWork`. Restore runs
  behind the context-reset fence; a new conversation runs through the context-reset path.
- **In-place reload** (`internal/agent/runtime/lifecycle`): `ReloadAgentEnvironment`, modeled on
  `RestartAgentProcess`:
  - resolve through `prepareExecutionEnvironment` and compute removed keys;
  - swap `runtimeEnv` and record pending removals;
  - stop only the agent, configure with `unset_env`, and start it;
  - call `InitializeSession` with the saved ACP session ID for `restore`, or `session/new` for
    `new_conversation`.
- **agentctl**: add `unset_env` on the configure request. The process manager deletes the keys
  from the accumulated environment before merging the overlay, and the instance reports
  `agent-unset-env-v1`.
- **Agent tool:** `reload_environment_kandev` in `core_registration.go` and
  `builtin_catalog.go`, and the `mcp.reload_environment` backend handler. Add
  `turnCompleteBlockedByEnvironmentReload` beside `turnCompleteBlockedByUserInput`. The
  continuation prompt uses the queued-message path.
- **Web:** session store projection, an environment notice in the composer notice area, menu
  items in `session-tab-menu.tsx` and `mobile-sessions-section.tsx`, and locale keys.

This is the least disruptive approach available. A process environment cannot change from outside, so
only the agent process restarts. It reuses the in-place restart, the launch resolver, and
conversation restore. The new state is only a fingerprint, an in-memory request, and a projection.

Executor compatibility. On every executor the agentctl instance and workspace survive.

| Executor | Transport | New or changed keys | Removed keys | Unsupported fallback |
| --- | --- | --- | --- | --- |
| Local, Worktree | standalone agentctl | overlay plus `runtimeEnv` | `unset_env` | none |
| SSH | remote agentctl | overlay | `unset_env` | none |
| Docker, Remote Docker | agentctl in kept container | overlay | `unset_env` removes baked env | none |
| Sprites | agentctl in kept sandbox | overlay | `unset_env` | none |
| Remote plugin | plugin agentctl | overlay | `unset_env` | none |
| Older agentctl | any | overlay | not supported | refuse with `agentctl_upgrade_required` when removal is needed |

No executor backend takes part in a reload, so one agentctl test and one lifecycle test cover
every executor.

Agent compatibility:

| Agent family | Restore capability | Mode |
| --- | --- | --- |
| Claude, Codex, Copilot, Cursor, OpenCode, and other built-ins with `CanRecover` unset or true | native load or resume | `restore` |
| Droid, Gemini, iFlow (`CanRecover=false`) | none | `new_conversation` after confirmation |
| Custom ACP | negotiated at initialize | `restore` if load or resume is reported, otherwise `new_conversation` |
| Passthrough terminal agents | not applicable | `unavailable` |

## ASCII UI preview

UI-01: Environment notice, desktop. Entry: task chat for a live session when the environment is
stale. The notice sits in the composer notice area above the input and is not separately
scrollable.

```text
+--------------------------------------------------------------------------+
| (!) Environment changed since this agent started                         |
|     NPM_TOKEN  changed    API_KEY  added    OLD_TOKEN  removed           |
|     Open terminals keep their current environment.  [Reload environment] |
+--------------------------------------------------------------------------+
| Message the agent...                                            [Send]   |
+--------------------------------------------------------------------------+
```

UI-02: Notice states (same region):

```text
Pending:   (~) Reload pending. Kandev reloads after the current turn.
Invalid:   (x) Environment cannot be reloaded: environment key "API_KEY"
               from repository web references an unavailable secret...
Done:      (ok) Environment reloaded: API_KEY added, NPM_TOKEN changed.
               Open a new terminal to use the reloaded values.      [x]
Unknown:   no notice; menu item stays available
```

UI-03: Phone. Same notice stacked inside the chat scroll owner, with wrapped key chips and a
full-width 44px button.

```text
+--------------------------------+
| (!) Environment changed        |
| NPM_TOKEN changed              |
| API_KEY added                  |
| Open terminals keep their      |
| current environment.           |
| [     Reload environment     ] |
+--------------------------------+
| Message the agent...    [Send] |
+--------------------------------+
```

UI-04: Session menu (desktop context menu and phone sessions section).

```text
Stop
Restart session
Reload environment            <- "Reload with new conversation" for agents that cannot restore;
                                 disabled with reason when unavailable
```

UI-05: New-conversation confirmation (desktop dialog; phone uses the same responsive dialog
primitive as a bottom sheet).

```text
+-------------------------------------------------------------+
| Reload with new conversation?                               |
|                                                             |
| Gemini cannot restore its conversation. Reloading starts a  |
| new conversation, so the agent loses its memory of earlier  |
| messages. Your workspace, terminals, and task chat stay.    |
|                                                             |
|                      [Cancel]  [Reload with new conversation] |
+-------------------------------------------------------------+
```

Structural requirements: the notice is placed above the composer, lists keys without values, has
one primary action, and keeps the terminal caveat visible. Spacing and icons are illustrative.
Maps to AC-001.1, AC-001.4, AC-001.7, AC-001.9, AC-001.10, AC-002.2, and AC-002.4.

## Tests

| AC | Evidence |
| --- | --- |
| AC-002.1, AC-002.3 to AC-002.5 | `internal/agent/runtime/environment/fingerprint_test.go`; `internal/agent/runtime/lifecycle/environment_status_test.go`; `internal/orchestrator/session_environment_test.go` |
| AC-001.1, AC-001.4, AC-001.5, AC-001.10 | `internal/orchestrator/environment_reload_test.go` (mode selection, confirmation, pending, preflight) |
| AC-001.2 | `internal/agent/runtime/lifecycle/manager_environment_reload_test.go`; `internal/agentctl/server/api/agent_unset_env_test.go`; `internal/agent/runtime/agentctl/unset_env_test.go` |
| AC-001.3, AC-001.6 | `manager_environment_reload_test.go`: only the agent restarts, the saved conversation is loaded, no `session/new`, no `AgentContextReset`, preflight failure leaves the agent running |
| AC-001.8 | Redaction assertions in the staleness, reload, and MCP handler tests |
| AC-003.1 to AC-003.4 | `internal/mcp/handlers/reload_environment_test.go`; `internal/orchestrator/environment_reload_workflow_test.go` |
| AC-001.9, AC-002.2 | `apps/web/hooks/domains/session/use-session-environment.test.ts` |

## E2E tests

| Flow | AC | File | Projects |
| --- | --- | --- | --- |
| Bind secret, stale marker, reload, agent sees value, conversation kept | AC-001.2, AC-001.3, AC-002.1 to AC-002.3 | `apps/web/e2e/tests/session/session-environment-reload.spec.ts` | chromium |
| Reload requested during turn becomes pending, then runs | AC-001.4 | same | chromium |
| Agent tool reload and continuation message | AC-003.1, AC-003.3 | same | chromium |
| Workspace process and open terminal survive reload | AC-001.3, AC-001.7 | `session-environment-reload.spec.ts` | chromium |
| Non-restorable agent confirmation and new conversation | AC-001.10 | `session-environment-reload.spec.ts` | chromium |
| Phone notice, menu, and confirmation | AC-001.9, AC-001.10, AC-002.2 | `apps/web/e2e/tests/session/mobile-session-environment-reload.spec.ts` | mobile-chrome |

## Work orders

- [ ] [Task 01: Applied fingerprint and stale projection](task-01-stale-projection.md)
- [ ] [Task 02: In-place reload and coordinator](task-02-reload-coordinator.md)
- [ ] [Task 03: Agent reload tool and workflow barrier](task-03-agent-reload-tool.md)
- [ ] [Task 04: Web notice, menu, docs, and E2E](task-04-web-reload-ui.md)

## Verification results

Pending.

## Risks

- In-place restore reuses `InitializeSession` with a token on a live instance. That path is
  exercised today by launch and resume, not by restart. Task 02 must prove model, mode, and MCP
  state survive it for every restore-capable family that has a test double.
- The agent's own child processes, such as background shells it started, end with it. The settled
  gate covers only background work that Kandev knows about.
- A removed key that also exists in the host process environment stays absent until a fresh
  launch.
- An agent-origin barrier that is never released would stall the workflow. Every coordinator
  exit path must clear it.
- Evaluating every live execution on each trigger is fine at current admission limits. Revisit
  it if limits grow.
