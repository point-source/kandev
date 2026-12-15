"use client";

import { useTranslation } from "react-i18next";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@kandev/ui/alert-dialog";
import {
  TASK_CONFIRM_ACTION_CLASS,
  TASK_CONFIRM_CLASS,
  TASK_CONFIRM_FOOTER_CLASS,
  TASK_CONFIRM_HEADER_CLASS,
} from "@/components/task/task-confirm-dialog-shared";

/** The only surface that sends accept_new_conversation. */
export function EnvironmentReloadConfirmDialog({
  open,
  onOpenChange,
  agentName,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  agentName: string | null;
  onConfirm: () => void;
}) {
  const { t } = useTranslation();
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent
        className={TASK_CONFIRM_CLASS}
        data-testid="environment-reload-confirm-dialog"
      >
        <AlertDialogHeader className={TASK_CONFIRM_HEADER_CLASS}>
          <AlertDialogTitle>{t("task:envReloadConfirmTitle")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t("task:envReloadConfirmBody", {
              agent: agentName || t("task:envReloadConfirmAgentFallback"),
            })}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter className={TASK_CONFIRM_FOOTER_CLASS}>
          <AlertDialogCancel
            className={TASK_CONFIRM_ACTION_CLASS}
            data-testid="environment-reload-confirm-cancel"
          >
            {t("common:cancel")}
          </AlertDialogCancel>
          <AlertDialogAction
            className={TASK_CONFIRM_ACTION_CLASS}
            data-testid="environment-reload-confirm"
            onClick={onConfirm}
          >
            {t("task:envReloadNewConversationAction")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
