import type { StoreApi } from "zustand";
import type { AppState } from "@/lib/state/store";
import type { WsHandlers } from "@/lib/ws/handlers/types";

export function registerSessionEnvironmentHandlers(store: StoreApi<AppState>): WsHandlers {
  return {
    "session.environment_status": (message) => {
      const payload = message.payload;
      if (!payload?.session_id) return;
      store.getState().setSessionEnvironment(payload.session_id, payload.environment ?? null);
    },
  };
}
