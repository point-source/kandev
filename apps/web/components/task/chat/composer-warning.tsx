import type { ComponentPropsWithoutRef, ReactNode } from "react";
import type { TablerIcon } from "@tabler/icons-react";

export type ComposerNoticeTone = "warning" | "neutral" | "success";

const FRAME_TONE: Record<ComposerNoticeTone, string> = {
  warning: "bg-amber-500/5",
  neutral: "bg-muted/40",
  success: "bg-success/5",
};

const ICON_TONE: Record<ComposerNoticeTone, string> = {
  warning: "text-amber-600",
  neutral: "text-muted-foreground",
  success: "text-success",
};

export function ComposerWarning({
  tone = "warning",
  ...props
}: Omit<ComponentPropsWithoutRef<"div">, "className"> & { tone?: ComposerNoticeTone }) {
  return (
    <div
      {...props}
      data-tone={tone}
      className={`border-border/60 ${FRAME_TONE[tone]} my-1 flex flex-col gap-1 rounded-md border px-2 py-2`}
    />
  );
}

export function ComposerWarningRow({
  icon: Icon,
  tone = "warning",
  children,
}: {
  icon: TablerIcon;
  tone?: ComposerNoticeTone;
  children: ReactNode;
}) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <Icon className={`size-4 shrink-0 ${ICON_TONE[tone]}`} aria-hidden="true" />
      {children}
    </div>
  );
}
