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
      showTerminalCaveat: true,
      changes,
    });
  });
});

describe("environmentNoticeView without in-place reload", () => {
  it("asks for a session restart when the session cannot reload in place", () => {
    const view = environmentNoticeView(
      env({
        status: "stale",
        changes,
        reload: { mode: "unavailable", pending: false, running: false },
      }),
      t,
    );
    expect(view).toMatchObject({
      state: "stale",
      message: "task:envReloadStaleRestart",
      showAction: false,
      changes,
    });
  });

  it("asks for a restart instead of a retry after a failure once reload is unavailable", () => {
    const view = environmentNoticeView(
      env({
        status: "stale",
        changes,
        reload: {
          mode: "unavailable",
          pending: false,
          running: false,
          last_result: { status: "failed", code: "reload_failed" },
        },
      }),
      t,
    );
    expect(view).toMatchObject({
      state: "stale",
      message: "task:envReloadStaleRestart",
      showAction: false,
    });
  });
});

describe("environmentNoticeView failure details", () => {
  it("names the conflicting or missing key and the post-stop restart failure", () => {
    const failed = (code: string, key?: string) =>
      environmentNoticeView(
        env({
          reload: {
            mode: "restore",
            pending: false,
            running: false,
            last_result: { status: "failed", code, key },
          },
        }),
        t,
      )?.message;
    expect(failed("conflict", "NPM_TOKEN")).toContain(
      'task:envReloadFailureConflictKey:{\\"key\\":\\"NPM_TOKEN\\"}',
    );
    expect(failed("secret_unavailable", "NPM_TOKEN")).toContain("envReloadFailureSecretKey");
    expect(failed("secret_unavailable")).toContain("envReloadFailureSecret");
    expect(failed("restart_failed")).toContain("envReloadFailureRestart");
    const invalid = environmentNoticeView(env({ status: "invalid", key: "NPM_TOKEN" }), t);
    expect(invalid?.message).toBe('task:envReloadInvalidKey:{"key":"NPM_TOKEN"}');
  });

  it("gives identical outcomes of different attempts different dismissal keys", () => {
    const succeeded = (id: string) =>
      environmentNoticeView(
        env({
          reload: {
            mode: "restore",
            pending: false,
            running: false,
            last_result: { id, status: "succeeded", mode: "restore", changes },
          },
        }),
        t,
      )?.key;
    expect(succeeded("a")).not.toBe(succeeded("b"));
  });
});
