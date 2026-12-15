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
  /** Open terminals keep the environment they started with. */
  showTerminalCaveat: boolean;
  dismissible: boolean;
  /** Identifies this projection and reload attempt, so a dismissal lasts until either changes. */
  key: string;
};

const FAILURE_KEYS: Record<string, string> = {
  conflict: "task:envReloadFailureConflict",
  agentctl_upgrade_required: "task:envReloadFailureAgentctl",
  restore_failed: "task:envReloadFailureRestore",
  restart_failed: "task:envReloadFailureRestart",
  auth_changed: "task:envReloadFailureAuth",
  secret_unavailable: "task:envReloadFailureSecret",
  confirmation_required: "task:envReloadFailureConfirmation",
  unavailable: "task:envReloadUnavailable",
};

/** Failure copy that names the environment key the failure is about. */
const KEYED_FAILURE_KEYS: Record<string, string> = {
  conflict: "task:envReloadFailureConflictKey",
  secret_unavailable: "task:envReloadFailureSecretKey",
};

function environmentReloadFailureText(
  result: Pick<SessionEnvironmentReloadResult, "code" | "key">,
  t: Translate,
): string {
  const code = result.code ?? "";
  const keyed = KEYED_FAILURE_KEYS[code];
  if (keyed && result.key) return t(keyed, { key: result.key });
  return t(FAILURE_KEYS[code] ?? "task:envReloadFailureGeneric");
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

type ViewFields = Omit<EnvironmentNoticeView, "key" | "showTerminalCaveat"> & {
  showTerminalCaveat?: boolean;
};

function view(fields: ViewFields, resultId?: string): EnvironmentNoticeView {
  return {
    ...fields,
    showTerminalCaveat: fields.showTerminalCaveat ?? fields.showAction,
    key: JSON.stringify([fields.state, fields.message, fields.changes, resultId ?? null]),
  };
}

function resultView(
  result: SessionEnvironmentReloadResult,
  t: Translate,
  stale: SessionEnvironmentChange[] | null,
): EnvironmentNoticeView {
  if (result.status === "failed") {
    const message = t("task:envReloadFailed", { reason: environmentReloadFailureText(result, t) });
    return view(
      {
        state: "failed",
        tone: "warn",
        message,
        changes: stale ?? [],
        showAction: stale !== null,
        dismissible: stale === null,
      },
      result.id,
    );
  }
  const message =
    result.mode === "new_conversation"
      ? t("task:envReloadSucceededNewConversation")
      : t("task:envReloadSucceeded");
  return view(
    {
      state: "succeeded",
      tone: "done",
      message,
      changes: result.changes ?? [],
      showAction: false,
      showTerminalCaveat: true,
      dismissible: true,
    },
    result.id,
  );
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
      message: environment.key
        ? t("task:envReloadInvalidKey", { key: environment.key })
        : t("task:envReloadInvalid"),
      changes: [],
      showAction: false,
      dismissible: false,
    });
  }
  if (environment.status === "stale") {
    const reloadable = environment.reload?.mode !== "unavailable";
    if (reloadable && last?.status === "failed")
      return resultView(last, t, environment.changes ?? []);
    return view({
      state: "stale",
      tone: "warn",
      message: reloadable ? t("task:envReloadStale") : t("task:envReloadStaleRestart"),
      changes: environment.changes ?? [],
      showAction: reloadable,
      dismissible: false,
    });
  }
  return last ? resultView(last, t, null) : null;
}
