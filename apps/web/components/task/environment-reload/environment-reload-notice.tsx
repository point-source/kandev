"use client";

import { useState } from "react";
import { IconAlertTriangle, IconCheck, IconLoader2, IconX } from "@tabler/icons-react";
import { useTranslation } from "react-i18next";
import { controlSizingClassName } from "@kandev/ui/control-sizing";
import {
  ComposerWarning,
  ComposerWarningRow,
  type ComposerNoticeTone,
} from "@/components/task/chat/composer-warning";
import { isSessionStoppable } from "@/hooks/domains/session/session-action-state";
import type { TaskSessionState } from "@/lib/types/http";
import type { SessionEnvironmentChange } from "@/lib/types/session-environment";
import { EnvironmentReloadConfirmDialog } from "./environment-reload-confirm-dialog";
import {
  useEnvironmentReloadAction,
  type EnvironmentReloadAction,
} from "./use-environment-reload-action";
import { environmentNoticeView, type EnvironmentNoticeView } from "./environment-notice-view";

const CHANGE_KIND_KEYS: Record<SessionEnvironmentChange["kind"], string> = {
  added: "task:envReloadKindAdded",
  changed: "task:envReloadKindChanged",
  removed: "task:envReloadKindRemoved",
};

const BUTTON_CLASS =
  "inline-flex shrink-0 cursor-pointer items-center rounded border border-border px-2 text-xs font-medium hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50";

function ChangeList({ changes }: { changes: SessionEnvironmentChange[] }) {
  const { t } = useTranslation();
  if (changes.length === 0) return null;
  return (
    <ul className="flex min-w-0 flex-wrap gap-x-3 gap-y-1 pl-6" data-testid="environment-changes">
      {changes.map((change) => (
        <li key={change.key} className="flex min-w-0 items-center gap-1 text-xs">
          <code className="truncate font-mono">{change.key}</code>
          <span className="text-muted-foreground">{t(CHANGE_KIND_KEYS[change.kind])}</span>
        </li>
      ))}
    </ul>
  );
}

const NOTICE_TONE: Record<EnvironmentNoticeView["tone"], ComposerNoticeTone> = {
  warn: "warning",
  busy: "neutral",
  done: "success",
};

function NoticeIcon(view: EnvironmentNoticeView) {
  if (view.tone === "busy") return IconLoader2;
  if (view.tone === "done") return IconCheck;
  return IconAlertTriangle;
}

function NoticeActions({
  view,
  action,
  onDismiss,
}: {
  view: EnvironmentNoticeView;
  action: EnvironmentReloadAction;
  onDismiss: () => void;
}) {
  const { t } = useTranslation();
  return (
    <span className="ml-auto flex shrink-0 items-center gap-1">
      {view.showAction && (
        <button
          type="button"
          data-testid="environment-reload-action"
          disabled={!action.available || action.busy}
          title={action.available ? undefined : t("task:envReloadUnavailable")}
          onClick={action.trigger}
          className={controlSizingClassName("standard", BUTTON_CLASS)}
        >
          {action.label}
        </button>
      )}
      {view.dismissible && (
        <button
          type="button"
          aria-label={t("task:dismiss")}
          data-testid="environment-reload-dismiss"
          onClick={onDismiss}
          className={controlSizingClassName(
            "icon",
            "inline-flex shrink-0 cursor-pointer items-center justify-center rounded hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring",
          )}
        >
          <IconX className="size-3" aria-hidden="true" />
        </button>
      )}
    </span>
  );
}

/** Environment status above the composer for the active live session. */
export function EnvironmentReloadNotice({
  taskId,
  sessionId,
  sessionState,
}: {
  taskId: string | null | undefined;
  sessionId: string | null | undefined;
  sessionState: TaskSessionState | null | undefined;
}) {
  const { t } = useTranslation();
  const live = !!sessionState && isSessionStoppable(sessionState);
  const action = useEnvironmentReloadAction(live ? (taskId ?? null) : null, sessionId ?? null);
  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const view = live ? environmentNoticeView(action.environment, t) : null;
  if (!view || view.key === dismissedKey) {
    return (
      <EnvironmentReloadConfirmDialog
        open={action.confirmOpen}
        onOpenChange={action.setConfirmOpen}
        agentName={action.agentName}
        onConfirm={action.confirm}
      />
    );
  }
  const Icon = NoticeIcon(view);
  const tone = NOTICE_TONE[view.tone];
  return (
    <ComposerWarning data-testid="environment-reload-notice" data-state={view.state} tone={tone}>
      <ComposerWarningRow icon={Icon} tone={tone}>
        <span className="min-w-0 flex-1 text-xs" role="status">
          {view.message}
        </span>
        <NoticeActions view={view} action={action} onDismiss={() => setDismissedKey(view.key)} />
      </ComposerWarningRow>
      <ChangeList changes={view.changes} />
      {view.showTerminalCaveat && (
        <p className="pl-6 text-xs text-muted-foreground">{t("task:envReloadTerminalCaveat")}</p>
      )}
      <EnvironmentReloadConfirmDialog
        open={action.confirmOpen}
        onOpenChange={action.setConfirmOpen}
        agentName={action.agentName}
        onConfirm={action.confirm}
      />
    </ComposerWarning>
  );
}
