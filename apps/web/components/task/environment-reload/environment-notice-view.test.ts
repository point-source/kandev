import { describe, expect, it } from "vitest";
import type { SessionEnvironment } from "@/lib/types/session-environment";
import { environmentNoticeView } from "./environment-notice-view";

const t = (key: string, options?: Record<string, unknown>) =>
  options ? `${key}:${JSON.stringify(options)}` : key;
const changes = [{ key: "NPM_TOKEN", kind: "changed" as const }];

function env(overrides: Partial<SessionEnvironment>): SessionEnvironment {
  return {
    status: "current",
    reload: { mode: "restore", pending: false, running: false },
    ...overrides,
  };
}

describe("environmentNoticeView", () => {
  it("hides a current session without a reload result", () => {
    expect(environmentNoticeView(env({}), t)).toBeNull();
    expect(environmentNoticeView(null, t)).toBeNull();
  });

  it("offers the reload action with changed keys when stale", () => {
    const view = environmentNoticeView(env({ status: "stale", changes }), t);
    expect(view).toMatchObject({ state: "stale", showAction: true, dismissible: false, changes });
  });

  it("shows pending and running without an action", () => {
    const pending = environmentNoticeView(
      env({
        status: "stale",
        changes,
        reload: { mode: "restore", pending: true, running: false, pending_origin: "agent" },
      }),
      t,
    );
    expect(pending).toMatchObject({
      state: "pending",
      message: "task:envReloadPendingAgent",
      showAction: false,
    });
    const running = environmentNoticeView(
      env({ status: "stale", reload: { mode: "restore", pending: true, running: true } }),
      t,
    );
    expect(running?.state).toBe("running");
  });

  it("keeps the stale action beside a failed reload and translates the failure code", () => {
    const view = environmentNoticeView(
      env({
        status: "stale",
        changes,
        reload: {
          mode: "restore",
          pending: false,
          running: false,
          last_result: { status: "failed", code: "secret_unavailable", error: "raw backend text" },
        },
      }),
      t,
    );
    expect(view).toMatchObject({ state: "failed", showAction: true, changes });
    expect(view?.message).toContain("task:envReloadFailureSecret");
    expect(view?.message).not.toContain("raw backend text");
  });

  it("reports a dismissible success with the applied keys", () => {
    const view = environmentNoticeView(
      env({
        reload: {
          mode: "restore",
          pending: false,
          running: false,
          last_result: { status: "succeeded", mode: "restore", changes },
        },
      }),
      t,
    );
    expect(view).toMatchObject({
      state: "succeeded",
      dismissible: true,
      showAction: false,
      changes,
    });
  });
});
