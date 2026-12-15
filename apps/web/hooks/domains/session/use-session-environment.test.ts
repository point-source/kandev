import { describe, expect, it, vi } from "vitest";
import { createAppStore } from "@/lib/state/store";
import type { SessionEnvironment } from "@/lib/types/session-environment";
import {
  beginSessionEnvironmentRead,
  hydrateSessionEnvironment,
  requestSessionEnvironmentReload,
} from "./use-session-environment";

const stale: SessionEnvironment = {
  status: "stale",
  changes: [{ key: "NPM_TOKEN", kind: "changed" }],
  reload: { mode: "restore", pending: false, running: false },
};

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

describe("hydrateSessionEnvironment", () => {
  it("stores the status response projection", async () => {
    const store = createAppStore();
    const request = vi.fn().mockResolvedValue({ session_id: "s1", environment: stale });

    await hydrateSessionEnvironment(store, { request }, "t1", "s1");

    expect(request).toHaveBeenCalledWith("task.session.status", {
      task_id: "t1",
      session_id: "s1",
    });
    expect(store.getState().sessionEnvironment.bySessionId.s1?.environment).toEqual(stale);
  });

  it("keeps a newer WebSocket update over a late status response", async () => {
    const store = createAppStore();
    const response = deferred<{ environment: SessionEnvironment }>();
    const request = vi.fn().mockReturnValue(response.promise);

    const hydration = hydrateSessionEnvironment(store, { request }, "t1", "s1");
    const current: SessionEnvironment = { status: "current" };
    store.getState().setSessionEnvironment("s1", current);
    response.resolve({ environment: stale });
    await hydration;

    expect(store.getState().sessionEnvironment.bySessionId.s1?.environment).toEqual(current);
  });

  it("keeps the newer of two overlapping status reads", () => {
    const current: SessionEnvironment = { status: "current" };
    for (const order of ["older first", "newer first"] as const) {
      const store = createAppStore();
      const older = beginSessionEnvironmentRead(store, "s1");
      const newer = beginSessionEnvironmentRead(store, "s1");
      if (order === "older first") {
        older(stale);
        newer(current);
      } else {
        newer(current);
        older(stale);
      }
      expect(store.getState().sessionEnvironment.bySessionId.s1?.environment).toEqual(current);
    }
  });

  it("does not recreate a deleted session from a late read or push", () => {
    const store = createAppStore();
    const read = beginSessionEnvironmentRead(store, "s1");
    store.getState().removeTaskSession("t1", "s1");

    read(stale);
    store.getState().setSessionEnvironment("s1", stale);

    expect(store.getState().sessionEnvironment.bySessionId.s1).toBeUndefined();
  });
});

describe("requestSessionEnvironmentReload", () => {
  it("sends accept_new_conversation only when confirmed", async () => {
    const request = vi.fn().mockResolvedValue({ queued: true });

    await requestSessionEnvironmentReload({ request }, "s1");
    await requestSessionEnvironmentReload({ request }, "s1", { acceptNewConversation: true });

    expect(request.mock.calls).toEqual([
      ["session.reload_environment", { session_id: "s1", accept_new_conversation: false }],
      ["session.reload_environment", { session_id: "s1", accept_new_conversation: true }],
    ]);
  });
});
