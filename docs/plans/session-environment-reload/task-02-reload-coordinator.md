---
id: "02-reload-coordinator"
title: "In-place reload and coordinator"
status: done
wave: 2
depends_on:
  - "01-stale-projection"
plan: "plan.md"
requirements:
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-001
acceptance_criteria:
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.1
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.2
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.3
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.4
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.5
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.6
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.8
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.10
system_design:
  - ../../specs/executors/system-design/session-environment-reload.md
---

# Task 02: In-place reload and coordinator

## Summary

Add the backend reload. It queues a request, waits until the session settles, preflights the
current environment, and restarts only the agent process inside the existing agentctl instance.
The restarted agent restores the same conversation. Agents that cannot restore reload with a new
conversation, but only after confirmation. Keys that are no longer bound are removed on every
executor through agentctl configure.

## In scope

- `Service.RequestEnvironmentReload(ctx, sessionID, origin, acceptNewConversation)`:
  - authorization through the `session.stop`/`session.launch` guard;
  - mode selection (`restore`, `new_conversation`, or `unavailable`) from `SupportsRecovery()`,
    the agentctl load/resume capability, and the resume token;
  - `confirmation_required` and `agent_cannot_restore` rejections;
  - coalesced in-memory requests and the `reload` sub-object of the projection.
- WebSocket action `session.reload_environment` and its handler.
- Settle-point execution on request, on `WAITING_FOR_INPUT`, and on the idle maintenance scan.
  Admission uses `withSessionPromptAdmission`, the lifecycle lock, and `sessionHasKnownIdleWork`.
- Lifecycle `Manager.ReloadAgentEnvironment`, modeled on `RestartAgentProcess`:
  - preflight through `resolveStrictEnvironment` and compute removed keys;
  - swap `runtimeEnv` and the fingerprint;
  - stop only the agent, configure with `unset_env`, and start it;
  - call `InitializeSession` with the saved ACP session ID (`restore`) or `session/new`
    (`new_conversation`, which publishes `AgentContextReset`);
  - upsert the runtime row;
  - on failure before the stop, roll back the snapshot. On a restore failure, keep the token.
- agentctl: `unset_env` on the configure request and on the client in
  `internal/agent/runtime/agentctl`, applied to `cfg.AgentEnv` before the overlay merge, plus the
  capability report. Preflight refuses a removal against an older agentctl.

## Out of scope

- Agent tool, workflow barrier, and continuation prompt (Task 03).
- Web UI (Task 04).
- Idle suspension changes.

## Acceptance

- A settled restore-capable session reloads with the same session ID, ACP session ID, worktree,
  workflow step, agentctl instance, and workspace processes. A new terminal and the agent see the
  current values, and a removed binding is absent. This holds on Local, SSH fake, Docker (baked
  key), Sprites, and plugin fixture executors.
- A request during an active turn, a pending clarification, a pending permission, or known
  background work stays pending and runs once after settle. Duplicate requests coalesce.
  `new_conversation` without confirmation is rejected.
- Preflight failure leaves the agent running with the old snapshot and a sanitized error. A
  restore failure keeps the resume token, never issues `session/new`, and leaves Restart session
  able to restore.

## Verification

```bash
(cd apps/backend && go test -trimpath -tags fts5 ./internal/orchestrator -run 'EnvironmentReload' -count=1)
(cd apps/backend && go test -race -trimpath -tags fts5 ./internal/orchestrator -run 'EnvironmentReload' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/agent/runtime/lifecycle -run 'ReloadAgentEnvironment|UnsetEnv|RestartAgentProcess|EnvironmentStatus' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/agentctl/server/process/... ./internal/agentctl/server/api/... -run 'UnsetEnv|Configure' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/agent/runtime/agentctl/... -run 'Configure|UnsetEnv' -count=1)
```

## Files likely touched

- `apps/backend/internal/orchestrator/environment_reload.go`, plus its test
- `apps/backend/internal/orchestrator/handlers/handlers.go`
- `apps/backend/pkg/websocket/actions.go`
- `apps/backend/internal/orchestrator/idle_session_reaper.go` (settle retry hook)
- `apps/backend/internal/agent/runtime/lifecycle/manager_environment_reload.go`, plus its test
- `apps/backend/internal/agent/runtime/lifecycle/manager_interaction.go` (shared restart helpers)
- `apps/backend/internal/agent/runtime/lifecycle/manager_launch.go` (configure `unset_env`)
- `apps/backend/internal/agent/runtime/lifecycle/execution_applied_environment.go`
- `apps/backend/internal/backendapp/adapters.go`
- `apps/backend/internal/orchestrator/event_handlers_workflow.go` (context-reset provider operation)
- `apps/backend/internal/orchestrator/handlers/environment_reload.go`
- `apps/backend/internal/agent/runtime/agentctl/client.go`, plus `unset_env_test.go`
- `apps/backend/internal/agentctl/types/agent_unset_env.go`
- `apps/backend/internal/agentctl/server/api/server.go`, `identity.go`, plus `agent_unset_env_test.go`
- `apps/backend/internal/agentctl/server/process/manager.go`

## Dependencies

Task 01 (applied fingerprint for removed keys and change lists).

## Risks

- Restore in place reuses `InitializeSession` with a token on a live instance. Verify that model,
  mode, and MCP state are reapplied as on resume. Do not regress `ResetAgentContext`, which must
  keep `session/new`.
- Lock ordering between prompt admission, the lifecycle lock, `acquireContextResetExclusive`, and
  stream callbacks. Follow `RestartAgentProcess` and do not hold orchestrator locks across
  lifecycle I/O.
- The Copilot plugin preflight reads `RuntimeEnvironment()`. Swap the snapshot before it runs.

## Parallelism

`sequential`

## Inputs

- Design sections: Reload coordinator, In-place reload, and Executor coverage.
- `manager_interaction.go`: `RestartAgentProcess`, `prepareAgentRestart`, and
  `initializeACPSessionForRestart`.
- `executor_resume.go`: definitions for the resume request.
- [Lifecycle evidence checklist](../../../.agents/skills/tdd/references/lifecycle-evidence.md)

## Results

Done. All verification commands pass, including the `-race` orchestrator run.

- Lifecycle `ReloadAgentEnvironment` reuses `restartAgentProcess` with a restore session ID. It
  admits through `admitExecutorPrompt`, the remote-instance lock, and
  `acquireContextResetExclusive`. Preflight resolves the current environment before the stop.
- A new-conversation reload runs through the context-reset path
  (`resetAgentContextWithProviderOperation`), so it records the reset message and replaces the
  conversation identity the same way Reset context does.
- agentctl removes `unset_env` keys from the accumulated `cfg.AgentEnv` base before the overlay
  merge and reports `agent-unset-env-v1`. The client refuses a removal against an agentctl
  without that capability, which preflight reports as `agentctl_upgrade_required`.
- Review follow-up:
  - The restart stops only the agent subprocess (`StopAgentProcess`), so terminals, VS Code, and
    workspace processes survive a reload and a context reset.
  - Restore mode requires the running agent to have negotiated `session/load` or
    `session/resume`, not only a saved ACP session ID.
  - Requests made during a running attempt wait for the next attempt; the workflow barrier holds
    through continuation handoff; admission claims `STARTING` atomically; a new-conversation
    reload keeps the lifecycle lock.
  - Continuations use a client queue ID, are dropped for stopped sessions, and say when the agent
    stopped without starting again (`restart_failed`).
  - An editor language-server lease no longer blocks a reload.
  - Projections and results clear when the execution ends, including idle suspension.
  - agentctl remembers removed keys and filters them from new shells and workspace processes.
  - Executor-auth and LLM-proxy provider keys the launch drops do not mark a session stale.
  - Value changes observed during a reload's read keep the session stale.
  - QA: promoting a workspace-only execution now captures the applied environment, so a session
    resumed after a backend restart reports stale changes instead of `unknown`.
  - A failed agent stop ends a restart before a replacement starts, matching managed-runtime
    startup recovery.
  - Reload applies the user's preferred shell over profile shell bindings, as launch does.
  - Profile updates from any API notify the orchestrator through a controller observer, so the
    stale notice no longer waits for the 30-second tick after settings-page edits.
  - The notice frame tone follows its state, and a stale notice on a session that cannot reload
    in place asks for a session restart.
  - Second review round:
    - Reload refreshes the retained run overlay, so a later Restart session does not bring back
      a removed or rotated value.
    - Captures fingerprint the same repository and profile reads that released the values, and a
      manager change log keeps changes that race a capture.
    - Reload reuses the launch's preferred shell instead of a new preference lookup.
    - A changed agent auth mode or LLM proxy policy fails with `auth_changed` before the stop.
    - Reload applies the tool-timeout floor and requires an initialized ACP agent.
    - Local host terminals strip keys a reload removed.
    - Coordinator attempts carry tokens, and continuations stay held until queued.
    - Failure logs carry only the sanitized code; the projection publishes `running`.
    - Passthrough sessions show the restart notice above the terminal toolbar.
- Deviations:
  - Coverage is mechanism-level. The reload path is executor-agnostic (configure, process
    restart, `session/load`), so no executor-specific reload test was added.
  - After a backend restart the applied fingerprint is unknown, so a reload cannot compute
    removed keys and reports no changes. Open: a removed binding's value can stay in the agent
    until a fresh launch; fixing it needs a persisted, value-free applied key inventory.
  - Corrected after QA: agentctl command execution already filters removed keys through the
    piped-process path; passthrough sessions are not reloadable and their stale notice asks for a
    session restart; the managed-runtime installer receives only explicitly passed environment.
