export type SessionEnvironmentChangeKind = "added" | "changed" | "removed";

export type SessionEnvironmentChange = {
  key: string;
  kind: SessionEnvironmentChangeKind;
};

export type SessionEnvironmentReloadMode = "restore" | "new_conversation" | "unavailable";

export type SessionEnvironmentReloadResult = {
  /** Identifies one finished attempt. */
  id?: string;
  status: "succeeded" | "failed";
  mode?: SessionEnvironmentReloadMode;
  code?: string;
  error?: string;
  /** Environment key a conflict or secret failure is about. */
  key?: string;
  changes?: SessionEnvironmentChange[];
};

export type SessionEnvironmentReload = {
  mode: SessionEnvironmentReloadMode;
  pending: boolean;
  running: boolean;
  pending_origin?: "user" | "agent";
  last_result?: SessionEnvironmentReloadResult;
};

/** Backend projection of a live session's applied environment. */
export type SessionEnvironment = {
  status: "current" | "stale" | "unknown" | "invalid";
  changes?: SessionEnvironmentChange[];
  error?: string;
  /** Environment key an invalid environment conflicts on. */
  key?: string;
  reload?: SessionEnvironmentReload;
};

export type SessionEnvironmentStatusPayload = {
  session_id: string;
  environment: SessionEnvironment | null;
};

/**
 * Environment projection per live session. revision increases on every
 * WebSocket update so a status response can detect a newer push; readSequence
 * is the newest status read applied. removedSessionIds keeps deleted sessions
 * from being recreated by a late read or push.
 */
export type SessionEnvironmentState = {
  bySessionId: Record<
    string,
    { environment: SessionEnvironment | null; revision: number; readSequence?: number }
  >;
  removedSessionIds: Record<string, true>;
};

/** Identifies a status read: its start order and the push revision it saw. */
export type SessionEnvironmentRead = { sequence: number; revision: number };

/** Stores a status response's environment for a read started earlier. */
export type SessionEnvironmentApplier = (
  environment: SessionEnvironment | null | undefined,
) => void;
