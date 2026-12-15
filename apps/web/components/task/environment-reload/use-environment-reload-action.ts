"use client";

import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { useAppStore } from "@/components/state-provider";
import { useToast } from "@/components/toast-provider";
import { useSessionEnvironment } from "@/hooks/domains/session/use-session-environment";

/**
 * Shared reload action for the notice and the session menus. A
 * new-conversation reload opens the confirmation first.
 */
export function useEnvironmentReloadAction(taskId: string | null, sessionId: string | null) {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { environment, hydrate, reload } = useSessionEnvironment(taskId, sessionId);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const agentName = useAppStore((state) => {
    const profileId = sessionId ? state.taskSessions.items[sessionId]?.agent_profile_id : null;
    if (!profileId) return null;
    return state.agentProfiles.items.find((p) => p.id === profileId)?.agent_name ?? null;
  });
  const mode = environment?.reload?.mode ?? "unavailable";
  const busy = environment?.reload?.pending === true || environment?.reload?.running === true;

  const send = useCallback(
    (acceptNewConversation: boolean) => {
      reload({ acceptNewConversation }).catch(() => {
        toast({ title: t("task:envReloadRequestFailed"), variant: "error" });
      });
    },
    [reload, t, toast],
  );

  const trigger = useCallback(() => {
    if (mode === "new_conversation") {
      setConfirmOpen(true);
      return;
    }
    if (mode === "restore") send(false);
  }, [mode, send]);

  const confirm = useCallback(() => {
    setConfirmOpen(false);
    send(true);
  }, [send]);

  const hydrateOnOpen = useCallback(
    (open: boolean) => {
      if (open) hydrate();
    },
    [hydrate],
  );

  return {
    environment,
    agentName,
    hydrate,
    hydrateOnOpen,
    mode,
    busy,
    available: mode !== "unavailable",
    label:
      mode === "new_conversation"
        ? t("task:envReloadNewConversationAction")
        : t("task:envReloadAction"),
    trigger,
    confirm,
    confirmOpen,
    setConfirmOpen,
  };
}

export type EnvironmentReloadAction = ReturnType<typeof useEnvironmentReloadAction>;
