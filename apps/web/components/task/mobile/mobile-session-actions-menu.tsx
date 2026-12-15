"use client";

import { useEffect, useRef, type RefObject } from "react";
import { IconDotsVertical } from "@tabler/icons-react";
import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { controlSizingClassName } from "@kandev/ui/control-sizing";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@kandev/ui/dropdown-menu";
import { EnvironmentReloadDropdownItem } from "@/components/task/environment-reload/environment-reload-dropdown-item";
import type { EnvironmentReloadAction } from "@/components/task/environment-reload/use-environment-reload-action";
import {
  isSessionDeletable,
  isSessionResumable,
  isSessionStoppable,
} from "@/hooks/domains/session/use-session-actions";
import { useResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import type { TaskSessionState } from "@/lib/types/http";
import { HandoffDropdownMenuSub } from "../handoff-profile-menu-items";
import { useSessionMenuOpeningGesture } from "./use-session-menu-opening-gesture";

type SessionActionsMenuProps = {
  triggerRef: RefObject<HTMLButtonElement | null>;
  taskId: string;
  state: TaskSessionState | null;
  isPrimary: boolean;
  onSetPrimary: () => void;
  onStop: () => void;
  onResume: () => void;
  onRestart: () => void;
  isRestarting: boolean;
  onAskDelete: () => void;
  onHandoffProfile: (profileId: string) => void;
  environmentReload: EnvironmentReloadAction;
};

type LifecycleItemsProps = Pick<
  SessionActionsMenuProps,
  "state" | "onStop" | "onResume" | "onRestart" | "isRestarting" | "environmentReload"
> & {
  onSelectDelete: () => void;
  onSelectReload: () => void;
};

function SessionLifecycleDropdownItems({
  state,
  onStop,
  onResume,
  onRestart,
  isRestarting,
  environmentReload,
  onSelectDelete,
  onSelectReload,
}: LifecycleItemsProps) {
  const { t } = useTranslation();
  const stoppable = !!state && isSessionStoppable(state);
  return (
    <>
      {stoppable && (
        <DropdownMenuItem className="cursor-pointer" onSelect={onStop} disabled={isRestarting}>
          {t("task:stop")}
        </DropdownMenuItem>
      )}
      {(isRestarting || stoppable) && (
        <DropdownMenuItem
          className="cursor-pointer max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
          onSelect={onRestart}
          disabled={isRestarting}
        >
          {t("task:restartSession")}
        </DropdownMenuItem>
      )}
      {stoppable && (
        <EnvironmentReloadDropdownItem action={environmentReload} onSelect={onSelectReload} />
      )}
      {state && isSessionResumable(state) && (
        <DropdownMenuItem className="cursor-pointer" onSelect={onResume} disabled={isRestarting}>
          {t("task:resume")}
        </DropdownMenuItem>
      )}
      {state && isSessionDeletable(state) && (
        <DropdownMenuItem
          className="cursor-pointer text-destructive focus:text-destructive"
          disabled={isRestarting}
          onSelect={onSelectDelete}
        >
          {t("task:delete")}
        </DropdownMenuItem>
      )}
    </>
  );
}

/** Exposes touch-accessible session actions and blocks conflicting lifecycle requests during restart. */
export function SessionActionsMenu({
  triggerRef,
  taskId,
  state,
  isPrimary,
  onSetPrimary,
  onAskDelete,
  onHandoffProfile,
  environmentReload,
  ...lifecycle
}: SessionActionsMenuProps) {
  const { t } = useTranslation();
  const { isMobile } = useResponsiveBreakpoint();
  const pendingDelete = useRef(false);
  const pendingReload = useRef(false);
  const { open, setOpen, triggerProps } = useSessionMenuOpeningGesture();
  const hydrateEnvironment = environmentReload.hydrate;
  useEffect(() => {
    if (open) hydrateEnvironment();
  }, [open, hydrateEnvironment]);
  const hasLifecycleAction =
    !!state &&
    (isSessionStoppable(state) || isSessionResumable(state) || isSessionDeletable(state));

  return (
    <DropdownMenu modal open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <Button
          ref={triggerRef}
          variant="ghost"
          size="icon-sm"
          className={controlSizingClassName("icon", "cursor-pointer")}
          {...triggerProps}
          aria-label={t("task:sessionActions")}
        >
          <IconDotsVertical className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        onClick={(e) => e.stopPropagation()}
        onCloseAutoFocus={(event) => {
          if (pendingReload.current) {
            pendingReload.current = false;
            environmentReload.trigger();
          }
          if (!pendingDelete.current) return;
          event.preventDefault();
          pendingDelete.current = false;
          onAskDelete();
        }}
      >
        <DropdownMenuItem
          className="cursor-pointer"
          onSelect={onSetPrimary}
          disabled={isPrimary || !state}
        >
          {t("task:setAsPrimary")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <SessionLifecycleDropdownItems
          state={state}
          environmentReload={environmentReload}
          onSelectReload={() => {
            pendingReload.current = true;
          }}
          onSelectDelete={() => {
            if (isMobile) pendingDelete.current = true;
            else onAskDelete();
          }}
          {...lifecycle}
        />
        {hasLifecycleAction && <DropdownMenuSeparator />}
        <HandoffDropdownMenuSub taskId={taskId} onSelectProfile={onHandoffProfile} />
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
