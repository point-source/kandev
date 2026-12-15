---
id: "01-stale-projection"
title: "Applied fingerprint and stale projection"
status: done
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-002
acceptance_criteria:
  - AC-EXECUTORS-SESSION-ENV-RELOAD-002.1
  - AC-EXECUTORS-SESSION-ENV-RELOAD-002.3
  - AC-EXECUTORS-SESSION-ENV-RELOAD-002.4
  - AC-EXECUTORS-SESSION-ENV-RELOAD-002.5
system_design:
  - ../../specs/executors/system-design/session-environment-reload.md
---

# Task 01: Applied fingerprint and stale projection

## Summary

Record a keyed, value-free fingerprint of each execution's applied environment. Re-evaluate live
sessions when bindings, profiles, or secrets change, and expose a session `environment`
projection over the status response and a WebSocket event.

## In scope

- `runtimeenv.Fingerprint`, its computation from configured definitions, and a key-level diff.
  Identities stay in backend memory; literals are SHA-256 hashed.
- Capture the applied fingerprint at launch, with slot references resolved under launch
  authority. A reconstructed execution reports `unknown`.
- Change observers on `secrets.Service` (update, delete) and the task service (slot-binding
  patch). Refresh on `repository.updated`, `executor.profile.updated`, `agent_profile.updated`,
  and the 30-second idle-reaper tick.
- Orchestrator projection, `session.environment_status` event, gateway relay, and
  `TaskSessionStatusResponse.Environment` with `status`, `changes`, and `error`.

## Out of scope

- Reload execution and the `reload` sub-object of the projection (Task 02).
- Web rendering (Task 04).

## Acceptance

- Changing a repository binding, an executor or agent profile env entry, a shared-slot target, or
  a bound secret value flips affected live sessions to `stale` with the correct key and kind.
  Unaffected sessions stay `current`.
- Reverting bindings or profile entries returns `current`. Conflicting bindings yield `invalid`
  with the sanitized conflict error. An execution without a captured fingerprint yields `unknown`.
- No projection, event, or log contains a value, secret ID, or identity.

## Verification

```bash
(cd apps/backend && go test -trimpath -tags fts5 ./internal/agent/runtime/environment -run 'Fingerprint' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/agent/runtime/lifecycle -run 'EnvironmentStatus|LaunchCapturesAppliedEnvironment' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/orchestrator -run 'SessionEnvironment' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/secrets -run 'TestHandlerNotifiesSecretChanges' -count=1)
(cd apps/backend && go test -trimpath -tags fts5 ./internal/task/service -run 'TestWorkspaceProfileBinding' -count=1)
```

## Files likely touched

- `apps/backend/internal/agent/runtime/environment/fingerprint.go`, plus its test
- `apps/backend/internal/agent/runtime/lifecycle/types.go`
- `apps/backend/internal/agent/runtime/lifecycle/execution_applied_environment.go`
- `apps/backend/internal/agent/runtime/lifecycle/environment_status.go`, plus its test
- `apps/backend/internal/agent/runtime/lifecycle/manager_launch.go`
- `apps/backend/internal/events/types.go`
- `apps/backend/internal/secrets/service.go`, `handlers.go`
- `apps/backend/internal/task/service/profile_secret_bindings.go`, `service.go`
- `apps/backend/internal/orchestrator/session_environment.go`, plus its test
- `apps/backend/internal/orchestrator/dto/dto.go`, `task_operations.go`, `idle_session_reaper.go`
- `apps/backend/internal/gateway/websocket/session_notifications.go`
- `apps/backend/pkg/websocket/actions.go`
- `apps/backend/internal/backendapp/` wiring

## Dependencies

None.

## Risks

- Re-reading repository and profile definitions must not reveal values or record secret use.
- A restored secret value keeps the marker until reload (no value revision).

## Parallelism

`sequential`

## Inputs

- Design sections: Applied fingerprint and Stale evaluation.
- `orchestrator/executor/task_environment.go`
- `lifecycle/environment_resolution.go`

## Results

Done. The fingerprint is in-memory only (no HMAC, no runtime metadata), so a backend restart
reports `unknown`. Value changes use reference marking through secrets and slot-binding
observers. AC-002.1 is satisfied within 30 seconds through the idle-reaper tick for edits that
publish no bus event. All verification commands pass.
