---
status: active
system: executors
created: 2026-12-14
owners:
  - kandev
---

# Session environment reload requirements

## Overview

Repository, executor-profile, and agent-profile secret bindings reach a task session when Kandev
provisions its environment or starts its agent. A binding added, removed, or repointed while the
session runs, or a bound secret whose value changes, does not reach that session. Operators
usually add a credential because the running agent asked for it, so the task that needs the
value is the one task that cannot receive it. Reset Environment discards the worktree, and idle
suspension cannot be triggered on demand.

This capability lets a running task session apply the current environment configuration with the
least possible disruption. Kandev restarts only the agent process inside the session's existing
runtime and restores the same conversation. Worktree, runtime, workspace processes, terminals, and
workflow state stay in place. Kandev marks sessions whose applied environment differs from
current configuration, offers an on-demand reload, and lets the agent request one.

The executor system owns this capability because it owns environment construction and the agent
process lifetime. Secret storage and repository bindings remain owned by
[repository and workspace secrets](../../workspaces/requirements/repository-secrets.md).

## Terminology

- **Applied environment:** The environment that Kandev resolved for the session's current agent
  process.
- **Current environment:** The environment that Kandev would resolve for the session now, under
  the same launch rules.
- **Stale session:** A live session whose applied environment differs from its current
  environment.
- **Reload:** Restart the session's agent process with the current environment and restore the
  same provider conversation. Nothing else in the session runtime is restarted.
- **Reload with new conversation:** The fallback for agents that cannot restore a conversation.
  It restarts the agent process with the current environment and starts a new provider
  conversation.
- **Settled:** No active turn, prompt dispatch, pending question, pending permission request,
  queued message, or known agent background work for the session.

## Requirements

### REQ-EXECUTORS-SESSION-ENV-RELOAD-001: On-demand environment reload

**Intent:** Apply current environment configuration to a running session without losing its work.

#### Acceptance criteria

- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.1:** When a task session has a running ACP agent that can
  restore its conversation, Kandev shall offer a Reload environment action for that session. When
  the agent cannot restore its conversation, Kandev shall offer Reload with new conversation
  instead. When the session uses a passthrough terminal agent, Kandev shall show the action as
  unavailable with a localized reason.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.2:** After a successful reload, the agent process, its
  child shells, and newly opened terminals shall see the current values of every repository,
  executor-profile, and agent-profile binding. A key whose binding Kandev no longer resolves
  shall be absent from them. This applies to Local, Worktree, Docker, Remote Docker, SSH,
  Sprites, and remote-plugin executors.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.3:** Reload shall preserve the task, the session identity,
  the provider conversation, the worktree, the branch, uncommitted files, and the workflow step.
  It shall not stop the session's runtime, container, sandbox, workspace processes such as dev
  servers and previews, editor or language services, or open terminals. It shall not cancel the
  session, complete a workflow step, or report an agent failure.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.4:** When reload is requested while the session is not
  settled, Kandev shall record one pending reload, show a Reload pending state, and run the reload
  after the session settles. It shall never interrupt an active turn, a pending question, or a
  pending permission request. Repeated requests before the reload runs shall produce one reload.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.5:** Before it stops the agent, Kandev shall resolve the
  current environment under launch rules and the existing launch authority. A conflicting, missing,
  or unauthorized binding shall block the reload with the same sanitized error that launch reports.
  The agent shall keep running on its applied environment, and the pending reload shall end with
  that error shown.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.6:** When the agent stops but the restarted agent cannot
  restore the conversation, Kandev shall keep the conversation's resume identity, show a
  diagnostic, and offer the existing session recovery actions. It shall not silently start a new
  conversation.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.7:** After a reload, terminals that were already open
  shall keep running with their previous environment. The reload result shall state that only
  newly opened terminals use the reloaded values.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.8:** Reload requests, results, events, logs, MCP tool
  results, and UI shall not contain secret values or secret IDs. They can name environment keys
  and configuration origins.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.9:** Only a caller who may stop and resume the session
  shall request a reload. Desktop and phone shall offer the same action, pending state, result,
  and error. Phone controls shall have touch targets of at least 44px without horizontal
  overflow. All copy shall be localized in every supported locale.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-001.10:** Reload with new conversation shall require an
  explicit confirmation. The confirmation shall state that the agent loses its memory of the
  conversation, and that the workspace, terminals, and visible task chat remain. A request
  without confirmation shall be rejected. After confirmation, it shall follow AC-001.2 to AC-001.5
  and AC-001.7, except that the provider conversation is new.

### REQ-EXECUTORS-SESSION-ENV-RELOAD-002: Stale environment marker

**Intent:** Tell the operator which running sessions need a reload and why.

#### Acceptance criteria

- **AC-EXECUTORS-SESSION-ENV-RELOAD-002.1:** When a binding is added, removed, or repointed on a
  repository attached to a live session, when an executor-profile or agent-profile environment
  entry used by the session changes, or when a bound secret's value changes, Kandev shall mark
  each affected live session stale within 30 seconds without a page reload.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-002.2:** The stale marker shall list each changed
  environment key with its change kind: added, removed, or changed. It shall show the marker next
  to the reload action on desktop and phone.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-002.3:** A successful reload shall clear the marker. When
  bindings and profile entries return to the applied environment, Kandev shall clear the marker
  without a reload. A changed secret value keeps the marker until the next reload, even if the
  value is later restored.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-002.4:** When current bindings conflict, the marker shall
  show the sanitized conflict error instead of a change list. When a reload fails because a bound
  secret is missing or unauthorized, the marker shall show that sanitized error.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-002.5:** Kandev shall not mark sessions that the change does
  not affect. When Kandev cannot establish the applied environment, for example after a backend
  restart that left no applied-environment record, it shall show no change list and shall not
  claim the session is current.

### REQ-EXECUTORS-SESSION-ENV-RELOAD-003: Agent-requested reload

**Intent:** Let an agent that asked for a credential apply it without operator action.

#### Acceptance criteria

- **AC-EXECUTORS-SESSION-ENV-RELOAD-003.1:** Agents in task sessions shall have a
  `reload_environment_kandev` tool. A call shall return immediately. When the session is stale
  or its applied environment is unknown, the result shall state that Kandev will reload after the
  current turn ends. When the session is known current, the result shall state that no bound
  environment change exists and that a secret must be bound to an attached repository, the
  executor profile, or the agent profile. Kandev shall not reload in that case.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-003.2:** When the session's agent cannot restore its
  conversation, or reload is otherwise unavailable, the tool shall return the reason and shall
  not schedule a reload. An agent shall never trigger Reload with new conversation.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-003.3:** When a turn ends with a pending agent-requested
  reload, Kandev shall defer workflow turn-complete transitions, perform the reload, and then
  send the agent one Kandev message that names the changed keys so the agent continues. The
  completion of that next turn shall follow the normal workflow rules.
- **AC-EXECUTORS-SESSION-ENV-RELOAD-003.4:** When an agent-requested reload is blocked, Kandev
  shall send the agent one Kandev message with the sanitized error. The agent shall continue on
  its applied environment, and the stale marker shall remain.

## Exclusions

- Automatic reload of stale sessions by a workspace setting. A follow-up can add it on top of
  this action.
- Changing the environment of a running process or of an open terminal, including typing
  commands into open shells.
- Reading secret values at use time through a new endpoint or command.
- Passing earlier conversation content to the new conversation in Reload with new conversation.
- Reload of passthrough terminal agents, never-started sessions, and taskless run sessions.
- Reload of a session that is idle-suspended. Its next resume already applies the current
  environment.
- Persisting a pending reload request across a backend restart. The stale marker remains, so the
  operator can request it again.

## References

- [Design](../system-design/session-environment-reload.md)
- [Decision](../../../decisions/2026-12-14-reload-session-environment-in-place.md)
- [Repository and workspace secrets](../../workspaces/requirements/repository-secrets.md)
- [Idle suspension](idle-runtime-parking.md)
- [Plan](../../../plans/session-environment-reload/plan.md)
