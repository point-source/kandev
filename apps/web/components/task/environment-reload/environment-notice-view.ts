import type {
  SessionEnvironment,
  SessionEnvironmentChange,
  SessionEnvironmentReloadResult,
} from "@/lib/types/session-environment";

type Translate = (key: string, options?: Record<string, unknown>) => string;

export type EnvironmentNoticeState =
  | "running"
  | "pending"
  | "invalid"
  | "stale"
  | "failed"
  | "succeeded";

export type EnvironmentNoticeView = {
  state: EnvironmentNoticeState;
  tone: "warn" | "busy" | "done";
  message: string;
  changes: SessionEnvironmentChange[];
  showAction: boolean;
  dismissible: boolean;
  /** Identifies this projection so a dismissal lasts until it changes. */
  key: string;
};

const FAILURE_KEYS: Record<string, string> = {
  conflict: "task:envReloadFailureConflict",
  agentctl_upgrade_required: "task:envReloadFailureAgentctl",
  restore_failed: "task:envReloadFailureRestore",
  secret_unavailable: "task:envReloadFailureSecret",
  confirmation_required: "task:envReloadFailureConfirmation",
  unavailable: "task:envReloadUnavailable",
};

export function environmentReloadFailureText(
  result: Pick<SessionEnvironmentReloadResult, "code">,
  t: Translate,
): string {
  return t(FAILURE_KEYS[result.code ?? ""] ?? "task:envReloadFailureGeneric");
}

function busyView(environment: SessionEnvironment, t: Translate): EnvironmentNoticeView | null {
  const reload = environment.reload;
  if (reload?.running) {
    return view({
      state: "running",
      tone: "busy",
      message: t("task:envReloadRunning"),
      changes: [],
      showAction: false,
      dismissible: false,
    });
  }
  if (!reload?.pending) return null;
  const message =
    reload.pending_origin === "agent"
      ? t("task:envReloadPendingAgent")
      : t("task:envReloadPendingUser");
  return view({
    state: "pending",
    tone: "busy",
    message,
    changes: environment.changes ?? [],
    showAction: false,
    dismissible: false,
  });
}

function view(fields: Omit<EnvironmentNoticeView, "key">): EnvironmentNoticeView {
  return { ...fields, key: JSON.stringify([fields.state, fields.message, fields.changes]) };
}

function resultView(
  result: SessionEnvironmentReloadResult,
  t: Translate,
  stale: SessionEnvironmentChange[] | null,
): EnvironmentNoticeView {
  if (result.status === "failed") {
    const message = t("task:envReloadFailed", { reason: environmentReloadFailureText(result, t) });
    return view({
      state: "failed",
      tone: "warn",
      message,
      changes: stale ?? [],
      showAction: stale !== null,
      dismissible: stale === null,
    });
  }
  const message =
    result.mode === "new_conversation"
      ? t("task:envReloadSucceededNewConversation")
      : t("task:envReloadSucceeded");
  return view({
    state: "succeeded",
    tone: "done",
    message,
    changes: result.changes ?? [],
    showAction: false,
    dismissible: true,
  });
}

/** Chooses the single environment notice for a session projection. */
export function environmentNoticeView(
  environment: SessionEnvironment | null,
  t: Translate,
): EnvironmentNoticeView | null {
  if (!environment) return null;
  const busy = busyView(environment, t);
  if (busy) return busy;
  const last = environment.reload?.last_result;
  if (environment.status === "invalid") {
    return view({
      state: "invalid",
      tone: "warn",
      message: t("task:envReloadInvalid"),
      changes: [],
      showAction: false,
      dismissible: false,
    });
  }
  if (environment.status === "stale") {
    if (last?.status === "failed") return resultView(last, t, environment.changes ?? []);
    return view({
      state: "stale",
      tone: "warn",
      message: t("task:envReloadStale"),
      changes: environment.changes ?? [],
      showAction: true,
      dismissible: false,
    });
  }
  return last ? resultView(last, t, null) : null;
}
