import type { SliceCreator } from "../../slice-creator";
import type {
  SessionEnvironment,
  SessionEnvironmentRead,
  SessionEnvironmentState,
} from "@/lib/types/session-environment";

export type SessionEnvironmentSliceState = { sessionEnvironment: SessionEnvironmentState };

export type SessionEnvironmentSlice = SessionEnvironmentSliceState & {
  /** Stores a WebSocket update. */
  setSessionEnvironment: (sessionId: string, environment: SessionEnvironment | null) => void;
  /** Stores a status response unless a push or a newer read landed since it started. */
  applySessionEnvironmentRead: (
    sessionId: string,
    environment: SessionEnvironment | null,
    read: SessionEnvironmentRead,
  ) => void;
};

export const defaultSessionEnvironmentState: SessionEnvironmentSliceState = {
  sessionEnvironment: { bySessionId: {}, removedSessionIds: {} },
};

export const createSessionEnvironmentSlice: SliceCreator<SessionEnvironmentSlice> = (set) => ({
  ...defaultSessionEnvironmentState,
  setSessionEnvironment: (sessionId, environment) =>
    set((draft) => {
      const state = draft.sessionEnvironment;
      if (state.removedSessionIds[sessionId]) return;
      const entry = state.bySessionId[sessionId];
      state.bySessionId[sessionId] = {
        environment,
        revision: (entry?.revision ?? 0) + 1,
        readSequence: entry?.readSequence,
      };
    }),
  applySessionEnvironmentRead: (sessionId, environment, read) =>
    set((draft) => {
      const state = draft.sessionEnvironment;
      const entry = state.bySessionId[sessionId];
      if (
        state.removedSessionIds[sessionId] ||
        (entry?.revision ?? 0) !== read.revision ||
        (entry?.readSequence ?? 0) > read.sequence
      ) {
        return;
      }
      state.bySessionId[sessionId] = {
        environment,
        revision: read.revision,
        readSequence: read.sequence,
      };
    }),
});
