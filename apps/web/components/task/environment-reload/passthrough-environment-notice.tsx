"use client";

import { useAppStore } from "@/components/state-provider";
import { EnvironmentReloadNotice } from "./environment-reload-notice";

/** The session environment notice above the passthrough terminal's status row. */
export function PassthroughEnvironmentNotice({
  taskId,
  sessionId,
}: {
  taskId: string | null;
  sessionId: string | null | undefined;
}) {
  const sessionState = useAppStore((state) =>
    sessionId ? (state.taskSessions.items[sessionId]?.state ?? null) : null,
  );
  return (
    <div className="px-2">
      <EnvironmentReloadNotice taskId={taskId} sessionId={sessionId} sessionState={sessionState} />
    </div>
  );
}
