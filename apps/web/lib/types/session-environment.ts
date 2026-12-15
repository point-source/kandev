export type SessionEnvironmentChangeKind = "added" | "changed" | "removed";

export type SessionEnvironmentChange = {
  key: string;
  kind: SessionEnvironmentChangeKind;
};

export type SessionEnvironmentReloadMode = "restore" | "new_conversation" | "unavailable";

export type SessionEnvironmentReloadResult = {
  status: "succeeded" | "failed";
  mode?: SessionEnvironmentReloadMode;
  code?: string;
  error?: string;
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
  reload?: SessionEnvironmentReload;
};

export type SessionEnvironmentStatusPayload = {
  session_id: string;
  environment: SessionEnvironment | null;
};

/**
 * Environment projection per live session. revision increases on every write
 * so a status response can detect a newer WebSocket update.
 */
export type SessionEnvironmentState = {
  bySessionId: Record<string, { environment: SessionEnvironment | null; revision: number }>;
};

/** Stores a status response's environment for a read started earlier. */
export type SessionEnvironmentApplier = (
  environment: SessionEnvironment | null | undefined,
) => void;
