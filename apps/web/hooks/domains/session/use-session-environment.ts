"use client";

import { useCallback } from "react";
import type { StoreApi } from "zustand";
import { useAppStore, useAppStoreApi } from "@/components/state-provider";
import type { AppState } from "@/lib/state/store";
import type {
  SessionEnvironment,
  SessionEnvironmentApplier,
} from "@/lib/types/session-environment";
import { getWebSocketClient } from "@/lib/ws/connection";

type Requester = {
  request: <T>(action: string, payload: Record<string, unknown>) => Promise<T>;
};

let lastReadSequence = 0;

/**
 * Starts a status read for a session. The returned function stores the
 * response's environment unless a WebSocket update or a newer read landed in
 * the meantime.
 */
export function beginSessionEnvironmentRead(
  store: StoreApi<AppState>,
  sessionId: string,
): SessionEnvironmentApplier {
  lastReadSequence += 1;
  const read = {
    sequence: lastReadSequence,
    revision: store.getState().sessionEnvironment.bySessionId[sessionId]?.revision ?? 0,
  };
  return (environment) => {
    store.getState().applySessionEnvironmentRead(sessionId, environment ?? null, read);
  };
}

/** Loads the environment projection from session status. */
export async function hydrateSessionEnvironment(
  store: StoreApi<AppState>,
  client: Requester,
  taskId: string,
  sessionId: string,
): Promise<void> {
  const apply = beginSessionEnvironmentRead(store, sessionId);
  const status = await client.request<{ environment?: SessionEnvironment | null }>(
    "task.session.status",
    { task_id: taskId, session_id: sessionId },
  );
  apply(status?.environment);
}

/** Queues a reload. Only the new-conversation confirmation sets acceptNewConversation. */
export function requestSessionEnvironmentReload(
  client: Requester,
  sessionId: string,
  options: { acceptNewConversation?: boolean } = {},
): Promise<unknown> {
  return client.request("session.reload_environment", {
    session_id: sessionId,
    accept_new_conversation: options.acceptNewConversation === true,
  });
}

/**
 * Session entry status reads fill the projection; menus call hydrate when
 * they open for a session that is not on screen.
 */
export function useSessionEnvironment(taskId: string | null, sessionId: string | null) {
  const store = useAppStoreApi();
  const environment = useAppStore((state) =>
    sessionId ? (state.sessionEnvironment.bySessionId[sessionId]?.environment ?? null) : null,
  );

  const hydrate = useCallback(() => {
    const client = getWebSocketClient();
    if (!client || !taskId || !sessionId) return;
    hydrateSessionEnvironment(store, client, taskId, sessionId).catch(() => undefined);
  }, [store, taskId, sessionId]);

  const reload = useCallback(
    (reloadOptions?: { acceptNewConversation?: boolean }) => {
      const client = getWebSocketClient();
      // i18n-exempt: internal rejection reason, callers show translated copy.
      if (!client || !sessionId) return Promise.reject(new Error("not connected"));
      return requestSessionEnvironmentReload(client, sessionId, reloadOptions);
    },
    [sessionId],
  );

  return { environment, hydrate, reload };
}
