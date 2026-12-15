import { cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createAppStore } from "@/lib/state/store";
import { sessionId, taskId } from "@/lib/types/http";
import type { SessionEnvironment } from "@/lib/types/session-environment";
import { useSessionResumption } from "./use-session-resumption";

const mocks = vi.hoisted(() => ({ request: vi.fn() }));
let store = createAppStore();

vi.mock("@/lib/ws/connection", () => ({
  getWebSocketClient: () => ({ request: mocks.request }),
}));
vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: ReturnType<typeof store.getState>) => unknown) =>
    selector(store.getState()),
  useAppStoreApi: () => store,
}));

afterEach(() => {
  cleanup();
  mocks.request.mockReset();
  store = createAppStore();
});

const stale: SessionEnvironment = {
  status: "stale",
  changes: [{ key: "NPM_TOKEN", kind: "changed" }],
  reload: { mode: "restore", pending: false, running: false },
};

function seedRunningSession() {
  store.getState().setConnectionStatus("connected");
  store.getState().setTaskSession({
    id: sessionId("session-1"),
    task_id: taskId("task-1"),
    state: "WAITING_FOR_INPUT",
    started_at: "2026-12-14T08:00:00Z",
    updated_at: "2026-12-14T08:00:00Z",
  });
}

function statusWith(environment: SessionEnvironment) {
  return {
    task_id: "task-1",
    session_id: "session-1",
    state: "WAITING_FOR_INPUT",
    updated_at: "2026-12-14T08:00:00Z",
    is_agent_running: true,
    is_resumable: true,
    needs_resume: false,
    environment,
  };
}

describe("session entry environment", () => {
  it("stores the environment from the session entry status read", async () => {
    seedRunningSession();
    mocks.request.mockImplementation(async (action: string) =>
      action === "task.session.status" ? statusWith(stale) : {},
    );

    renderHook(() => useSessionResumption("task-1", "session-1", false));

    await waitFor(() =>
      expect(store.getState().sessionEnvironment.bySessionId["session-1"]?.environment).toEqual(
        stale,
      ),
    );
    const statusReads = mocks.request.mock.calls.filter(([a]) => a === "task.session.status");
    expect(statusReads).toHaveLength(1);
  });

  it("keeps a WebSocket update that lands while the status read is in flight", async () => {
    seedRunningSession();
    let respond: (value: unknown) => void = () => {};
    mocks.request.mockImplementation((action: string) =>
      action === "task.session.status"
        ? new Promise((done) => {
            respond = done;
          })
        : Promise.resolve({}),
    );

    renderHook(() => useSessionResumption("task-1", "session-1", false));
    await waitFor(() => expect(mocks.request).toHaveBeenCalled());
    const pushed: SessionEnvironment = { status: "current" };
    store.getState().setSessionEnvironment("session-1", pushed);
    respond(statusWith(stale));

    await waitFor(() =>
      expect(store.getState().taskSessions.items["session-1"]?.state).toBe("WAITING_FOR_INPUT"),
    );
    await new Promise((done) => setTimeout(done, 0));
    expect(store.getState().sessionEnvironment.bySessionId["session-1"]?.environment).toEqual(
      pushed,
    );
  });
});
