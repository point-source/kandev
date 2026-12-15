"use client";

import { useTranslation } from "react-i18next";
import { DropdownMenuItem } from "@kandev/ui/dropdown-menu";
import type { EnvironmentReloadAction } from "./use-environment-reload-action";

/** Phone session-menu entry; the owner runs the action after the menu closes. */
export function EnvironmentReloadDropdownItem({
  action,
  onSelect,
}: {
  action: EnvironmentReloadAction;
  onSelect: () => void;
}) {
  const { t } = useTranslation();
  if (!action.environment) return null;
  return (
    <DropdownMenuItem
      className="cursor-pointer flex-col items-start max-md:min-h-[44px] [@media(any-pointer:coarse)]:min-h-[44px]"
      data-testid="session-menu-reload-environment"
      disabled={!action.available || action.busy}
      onSelect={onSelect}
    >
      {action.label}
      {!action.available && (
        <span className="text-xs text-muted-foreground">{t("task:envReloadUnavailable")}</span>
      )}
    </DropdownMenuItem>
  );
}
