# ADR-2026-12-14-reload-session-environment-in-place: Reload a running session's environment by restarting only its agent process

**Status:** proposed
**Date:** 2026-12-14
**Area:** backend, frontend, security, protocol

## Context

[ADR-2026-08-03](2026-08-03-scope-and-merge-repository-secrets.md) resolves repository, executor
profile, and agent profile bindings when Kandev provisions or freshly launches a session. A running
process keeps that snapshot. Operators often add a credential because a running agent asked for
it, and that task cannot receive it without Reset Environment, which discards the worktree.

A process's environment cannot be changed from outside. Some restart is unavoidable, and the goal
is the smallest one. A session runtime has layers: the agentctl instance and its container or
sandbox, workspace processes such as dev servers and previews, terminals, the agent process, and
the provider conversation. Idle suspension already re-resolves the environment on resume, but it
deletes the standalone instance and restarts remote SSH agentctl. The in-place
`restartAgentProcess` keeps the instance but reuses the old snapshot and starts a new
conversation.

## Decision

A running session applies current environment configuration only through an explicit reload. The
reload restarts only the agent process inside the existing agentctl instance.

- Reload re-resolves the environment under launch rules before stopping anything. A failure
  leaves the agent running on its applied environment.
- The restarted agent restores the same conversation with the saved token. Kandev never silently
  substitutes a new conversation.
- Agents that cannot restore get an operator-confirmed "Reload with new conversation" fallback.
  Agents cannot trigger that fallback themselves.
- Reload runs only when the session is settled. Requests made while it is busy wait.
- agentctl configure accepts keys to remove. Keys Kandev supplied before and no longer resolves
  are removed, including values baked into a Docker container.
- Kandev keeps a keyed, value-free fingerprint of the applied environment, used to mark stale
  sessions and name changed keys.
- Open terminals and other running processes are never mutated.
- An agent can request a reload after its turn. Kandev holds workflow turn-complete transitions,
  reloads, and sends the agent one continuation message.

This amends ADR-2026-08-03's runtime propagation: an explicit reload also resolves current
bindings. The snapshot rule for processes and terminals that are not restarted remains unchanged.

## Consequences

- An operator or agent can apply a newly bound credential without losing unpushed work, running
  dev servers, terminals, or the conversation.
- The agent process restarts, so its in-memory state and its own child processes end. Kandev's
  settled gate refuses while it knows of agent background work.
- Droid, Gemini, iFlow, and custom agents without load or resume can reload only with a new
  conversation.
- Secret updates and agent-profile edits must publish bus events so stale detection can run.
- Removal requires an agentctl that supports unsetting keys. Older agentctl versions refuse a
  removal reload rather than keep a stale key.
- Pending reload requests live in memory. A backend restart drops them, and the stale marker
  remains.

## Alternatives Considered

1. **Mutate the running process environment.** Rejected because an operating system cannot change
   another process's environment.
2. **Inject `export` commands into open shells.** Rejected because secret values would land in
   terminal scrollback and shell history.
3. **Read secrets at use time through an agentctl endpoint or CLI.** Rejected because it adds a new
   secret-read path with its own authorization. It also helps only commands launched through it.
4. **Suspend and resume the session as idle suspension does.** Rejected because it deletes the
   standalone instance and restarts SSH agentctl. That ends workspace processes and remote
   terminals that an in-place restart keeps.
5. **Reset Environment after pushing the branch.** Rejected because it publishes work that the
   workflow keeps local until review.
6. **Reload automatically when configuration changes.** Deferred. A workspace setting can build on
   the explicit reload after the manual path is proven.
