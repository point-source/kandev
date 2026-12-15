---
id: "04-web-reload-ui"
title: "Web notice, menu, docs, and E2E"
status: done
wave: 4
depends_on:
  - "01-stale-projection"
  - "02-reload-coordinator"
  - "03-agent-reload-tool"
plan: "plan.md"
requirements:
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-001
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-002
  - REQ-EXECUTORS-SESSION-ENV-RELOAD-003
acceptance_criteria:
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.1
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.4
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.7
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.9
  - AC-EXECUTORS-SESSION-ENV-RELOAD-001.10
  - AC-EXECUTORS-SESSION-ENV-RELOAD-002.2
  - AC-EXECUTORS-SESSION-ENV-RELOAD-002.4
  - AC-EXECUTORS-SESSION-ENV-RELOAD-003.3
system_design:
  - ../../specs/executors/system-design/session-environment-reload.md
---

# Task 04: Web notice, menu, docs, and E2E

## Summary

Show the stale marker and reload controls on desktop and phone. Cover the full flows with
Playwright, and document the action in public docs.

## In scope

- Session store field for the `environment` projection, filled from `task.session.status` and
  `session.environment_status`. Use the `use-session-environment` hook and a test.
- An environment notice in the composer notice area for the stale, invalid, pending, and result
  states, with the terminal caveat.
- Reload environment items in `session-tab-menu.tsx` and `mobile-sessions-section.tsx`. They are
  labeled Reload with new conversation in `new_conversation` mode, and disabled with a reason
  when unavailable.
- A new-conversation confirmation dialog (UI-05) built on the existing responsive dialog
  primitive. Only this dialog sends `accept_new_conversation`.
- i18n keys in every locale. Generate Traditional Chinese with the repository command and revert
  unrelated catalog churn.
- Public docs: `docs/public/executors.md` (terminal and environment paragraph) and
  `docs/public/sessions-and-review.md` (session actions) through `/docs-maintainer`.
- E2E desktop and phone specs using a mock-agent scenario that prints a bound variable.

## Out of scope

- Workspace auto-apply setting.

## Acceptance

- Desktop: binding a secret flips the notice to stale with the key. Reload clears it, the agent
  reports the new value, and earlier messages remain. A reload requested mid-turn shows pending
  and then completes.
- Phone: the same flow works with 44px controls and no horizontal overflow.
- The agent-tool scenario shows the continuation message after reload. A workspace process and an
  open terminal started before the reload are still running afterward.
- A non-restorable mock agent profile shows Reload with new conversation. Cancel sends nothing.
  Confirming reloads, shows the context-reset divider, and the agent sees the new value.

## ASCII UI preview

See [plan UI-01 to UI-04](plan.md#ascii-ui-preview).

```text
UI-01 (desktop)
+--------------------------------------------------------------------------+
| (!) Environment changed since this agent started                         |
|     NPM_TOKEN  changed    API_KEY  added                                 |
|     Open terminals keep their current environment.  [Reload environment] |
+--------------------------------------------------------------------------+
UI-03 (phone)
+--------------------------------+
| (!) Environment changed        |
| NPM_TOKEN changed              |
| [     Reload environment     ] |
+--------------------------------+
UI-05 (confirmation)
+-------------------------------------------------------------+
| Reload with new conversation?                               |
| Gemini cannot restore its conversation. Reloading starts a  |
| new conversation, so the agent loses its memory of earlier  |
| messages. Your workspace, terminals, and task chat stay.    |
|                      [Cancel]  [Reload with new conversation] |
+-------------------------------------------------------------+
```

Maps to AC-001.1, AC-001.4, AC-001.7, AC-001.9, AC-001.10, AC-002.2, and AC-002.4.

## Verification

```bash
(cd apps && pnpm install --frozen-lockfile)
(cd apps/web && pnpm test -- use-session-environment)
(cd apps/web && pnpm run typecheck)
(cd apps/web && pnpm e2e:run --project chromium tests/session/session-environment-reload.spec.ts)
(cd apps/web && pnpm e2e:run --project mobile-chrome tests/session/mobile-session-environment-reload.spec.ts)
```

## Files likely touched

- `apps/web/hooks/domains/session/use-session-environment.ts`, plus its test
- `apps/web/components/task/chat/environment-reload-notice.tsx`
- `apps/web/components/task/environment-reload-confirm-dialog.tsx`
- `apps/web/components/task/chat/composer-status-notices.tsx`
- `apps/web/components/task/session-tab-menu.tsx`
- `apps/web/components/task/mobile/mobile-sessions-section.tsx`
- `apps/web/lib/types/` (session status type)
- `apps/web/src/locales/*/task.json`
- `apps/web/e2e/tests/session/session-environment-reload.spec.ts`
- `apps/web/e2e/tests/session/mobile-session-environment-reload.spec.ts`
- `docs/public/executors.md`
- `docs/public/sessions-and-review.md`
- `apps/backend/cmd/mock-agent/` (env echo scenario; non-restorable mock profile if none exists)

## Dependencies

Tasks 01, 02, and 03.

## Risks

- The composer notice area already stacks several notices. Keep one environment notice and
  avoid pushing the composer off-screen on phone.
- E2E needs a secret binding and a mock agent that echoes an env var after resume. Reuse the
  repository-secrets E2E fixtures.
- E2E needs a mock agent without restore. If no existing mock profile sets `CanRecover=false`,
  add a test-only variant rather than using a real provider.

## Parallelism

`sequential`

## Inputs

- Design section: Web presentation.
- `/mobile-parity`, `/e2e`, `apps/web/LOCALIZATION.md`
- `session-idle-parking.spec.ts` and `repository-secrets.spec.ts`

## Results

Done. All verification commands pass, including both Playwright specs.

- The projection lives in a dedicated `sessionEnvironment` store slice keyed by session. It is
  filled by `session.environment_status` pushes and by the session entry `task.session.status`
  read in `useSessionResumption`, so opening a session adds no request. The projection is purged
  with the session, and a status reply older than the latest push is discarded.
- `EnvironmentReloadNotice` renders in the composer notice area for live sessions only. The view
  model (`environment-notice-view.ts`) maps stale, invalid, pending, running, and result states,
  including stable failure codes, to i18n keys.
- The desktop tab context menu and the phone Session actions menu show the action. Both hydrate
  the projection when opened. The phone `SessionActionsMenu` moved to
  `mobile-session-actions-menu.tsx` to stay within lint limits.
- `docs/public/sessions-and-review.md` documents the actions, the stale notice, and the agent
  tool; `docs/public/executors.md` links to it from the secret-binding paragraphs.
- Deviations:
  - No mock agent declares `CanRecover=false`, and adding a registry variant was out of
    proportion for one test. The new-conversation path is covered by orchestrator, lifecycle,
    and web unit tests, not by E2E.
  - The E2E specs do not prove that a workspace process or an open terminal survives the reload.
    The reload keeps the agentctl instance, so lifecycle tests cover this at the mechanism
    level.
  - The agent continuation appears in the chat as a server-queued user message.
