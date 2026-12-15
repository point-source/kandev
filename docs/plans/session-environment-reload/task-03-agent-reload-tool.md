---
id: "03-agent-reload-tool"
title: "Agent reload tool and workflow barrier"
status: done
wave: 3
depends_on:
  - "02-reload-coordinator"
plan: "plan.md"
requirements:
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-003
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-001
acceptance_criteria:
  - AC-EXECUTORS-SESSION-ENV-RELOAD-003.1
  - AC-EXECUTORS-SESSION-ENV-RELOAD-003.2
  - AC-EXECUTORS-SESSION-ENV-RELOAD-003.3
  - AC-EXECUTORS-SESSION-ENV-RELOAD-003.4
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.8
system_design:
  - ../../specs/executors/system-design/session-environment-reload.md
---

# Task 03: Agent reload tool and workflow barrier

## Summary

Let an agent request a reload after its turn. Kandev holds workflow turn-complete transitions while
the agent-origin reload is pending, reloads, and sends the agent one continuation message with the
changed keys or the sanitized error.

## In scope

- `reload_environment_kandev` tool in `core_registration.go` on the Kanban task surface, plus its
  `PackageCore` catalog entry and description text. The text says the reload happens after the
  turn and tells the agent to end its turn.
- WebSocket action `mcp.reload_environment` and the backend handler. It answers synchronously
  from the staleness projection and mode: current, cannot restore, unavailable, or scheduled. It
  never requests `new_conversation`.
- `turnCompleteBlockedByEnvironmentReload` at every turn-complete entrypoint that already checks
  `turnCompleteBlockedByUserInput`. It keeps the pending step signal.
- Coordinator hook: after an agent-origin reload succeeds or fails, deliver one Kandev-authored
  prompt through the queued-message path, and release the barrier on every exit path.

## Out of scope

- Operator UI (Task 04).
- Automatic reload without a request.

## Acceptance

- A tool call on a `current` session returns the no-change text and schedules nothing. On a
  session whose mode is not `restore`, such as Droid, Gemini, iFlow, or passthrough, it returns
  the reason. Otherwise it returns the after-turn text, and
  exactly one reload runs after the turn ends.
- A workflow step with an on-turn-complete transition does not move during an agent-origin
  reload. It evaluates normally on the continuation turn.
- A blocked reload sends one message with the sanitized error. No tool result or message contains
  a secret value or ID.

## Verification

```bash
(cd apps/backend && go test -trimpath -tags fts5 ./internal/mcp/server ./internal/mcp/profile -run 'ReloadEnvironment|BuiltinCatalog|ToolCount' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/mcp/handlers -run 'ReloadEnvironment' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/orchestrator -run 'EnvironmentReload|TurnCompleteBlocked' -count=1)
(cd apps/backend && go test -trimpath ./cmd/mock-agent -run 'EnvironmentReload|EnvironmentProbe' -count=1)
```

## Files likely touched

- `apps/backend/internal/mcp/server/core_registration.go`
- `apps/backend/internal/mcp/server/reload_environment.go`, plus its test
- `apps/backend/internal/mcp/profile/builtin_catalog.go`
- `apps/backend/pkg/websocket/actions.go`
- `apps/backend/internal/mcp/handlers/handlers.go`
- `apps/backend/internal/mcp/handlers/reload_environment.go`, plus its test
- `apps/backend/internal/orchestrator/event_handlers_workflow.go`
- `apps/backend/internal/orchestrator/environment_reload.go`
- `apps/backend/internal/orchestrator/environment_reload_agent.go`
- `apps/backend/internal/orchestrator/environment_reload_workflow_test.go`
- `apps/backend/internal/backendapp/helpers.go` (handler wiring)
- `apps/backend/cmd/mock-agent/environment_reload_scenario.go` (`env-reload-request` and
  `env-probe` scenarios for Task 04 E2E)

## Dependencies

Task 02.

## Risks

- A barrier left set after a crash or a dropped request would stall the workflow. The barrier
  reads the in-memory request, so a restart clears both.
- Workflow engine and legacy turn-complete paths both need the check. Enumerate every call site
  of `turnCompleteBlockedByUserInput`.

## Parallelism

`sequential`

## Inputs

- Design section: Agent tool and workflow barrier.
- `set_task_title_kandev` and `step_complete_kandev` handler paths.
- `clarification_guard.go`

## Results

Done. All verification commands pass.

- The tool registers on the Kanban task surface, without a new capability. The backend handler
  checks that the session belongs to the calling task and authorizes it as session control.
- The tool result is `{status, message}` with status `scheduled`, `current`, or `refused`.
- `turnCompleteBlockedByEnvironmentReload` runs beside `turnCompleteBlockedByUserInput` in the
  legacy and engine turn-complete paths. It keeps the pending step signal. A mutation that drops
  the engine check fails `TestTurnCompleteBlockedByAgentEnvironmentReload`.
- The continuation prompt is queued as `server` and dispatched through the promptable drain. It
  names keys and change kinds, or carries the sanitized error. It never includes values or IDs.
