import { createHash } from "node:crypto";
import type { ApiClient } from "./api-client";
import { waitForAgentMessage } from "./session";
import type { SeedData } from "../fixtures/test-base";

export const RELOAD_KEY = "E2E_RELOAD_TOKEN";

/** Mirrors the mock agent's env-probe output, so tests never render a value. */
export function envProbeText(value: string): string {
  const digest = createHash("sha256").update(value).digest("hex").slice(0, 12);
  return `env-probe ${RELOAD_KEY} sha256:${digest}`;
}

export type EnvironmentReloadFixture = {
  taskId: string;
  sessionId: string;
  secretId: string;
  cleanup: () => Promise<void>;
};

/** Binds a secret to the repository and starts a task whose agent reports it. */
export async function startEnvironmentReloadTask(
  apiClient: ApiClient,
  seedData: SeedData,
  title: string,
  firstValue: string,
): Promise<EnvironmentReloadFixture> {
  const secret = await apiClient.createSecret(`${title} secret`, firstValue);
  await apiClient.updateRepository(seedData.repositoryId, {
    secret_bindings: [{ key: RELOAD_KEY, secret_id: secret.id }],
  });
  const cleanup = async () => {
    await apiClient.updateRepository(seedData.repositoryId, { secret_bindings: [] });
    await apiClient.deleteSecretIfPresent(secret.id);
  };
  try {
    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      title,
      seedData.agentProfileId,
      {
        description: "/e2e:env-probe",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    if (!task.session_id) throw new Error("task creation did not return a session_id");
    await waitForAgentMessage(apiClient, task.session_id, envProbeText(firstValue));
    return { taskId: task.id, sessionId: task.session_id, secretId: secret.id, cleanup };
  } catch (error) {
    await cleanup();
    throw error;
  }
}

export async function updateSecretValue(
  apiClient: ApiClient,
  secretId: string,
  value: string,
): Promise<void> {
  const response = await apiClient.rawRequest("PUT", `/api/v1/secrets/${secretId}`, { value });
  if (!response.ok) {
    throw new Error(`update secret failed (${response.status}): ${await response.text()}`);
  }
}
