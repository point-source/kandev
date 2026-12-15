import type { SliceCreator } from "../../slice-creator";
import type { SessionEnvironment, SessionEnvironmentState } from "@/lib/types/session-environment";

export type SessionEnvironmentSliceState = { sessionEnvironment: SessionEnvironmentState };

export type SessionEnvironmentSlice = SessionEnvironmentSliceState & {
  setSessionEnvironment: (sessionId: string, environment: SessionEnvironment | null) => void;
};

export const defaultSessionEnvironmentState: SessionEnvironmentSliceState = {
  sessionEnvironment: { bySessionId: {} },
};

export const createSessionEnvironmentSlice: SliceCreator<SessionEnvironmentSlice> = (set) => ({
  ...defaultSessionEnvironmentState,
  setSessionEnvironment: (sessionId, environment) =>
    set((draft) => {
      const revision = (draft.sessionEnvironment.bySessionId[sessionId]?.revision ?? 0) + 1;
      draft.sessionEnvironment.bySessionId[sessionId] = { environment, revision };
    }),
});
