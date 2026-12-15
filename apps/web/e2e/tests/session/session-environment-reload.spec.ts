import { expect, test } from "../../fixtures/test-base";
import { openTaskSession, waitForAgentMessage } from "../../helpers/session";
import {
  envProbeText,
  RELOAD_KEY,
  startEnvironmentReloadTask,
  updateSecretValue,
} from "../../helpers/environment-reload";

const FIRST_VALUE = "e2e-reload-first-value";
const SECOND_VALUE = "e2e-reload-second-value";

test.describe("session environment reload", () => {
  test("reloads a stale environment in place and keeps the conversation", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(180_000);
    const fixture = await startEnvironmentReloadTask(
      apiClient,
      seedData,
      "Environment reload operator",
      FIRST_VALUE,
    );
    try {
      const session = await openTaskSession(testPage, fixture.taskId);
      await updateSecretValue(apiClient, fixture.secretId, SECOND_VALUE);

      const notice = testPage.getByTestId("environment-reload-notice");
      await expect(notice).toHaveAttribute("data-state", "stale", { timeout: 30_000 });
      await expect(notice.getByTestId("environment-changes")).toContainText(RELOAD_KEY);
      await expect(notice).toContainText("Open terminals keep their current environment.");
      await expect(testPage.locator("body")).not.toContainText(SECOND_VALUE);

      await notice.getByTestId("environment-reload-action").click();
      await expect(notice).toHaveAttribute("data-state", "succeeded", { timeout: 60_000 });

      await session.sendMessage("/e2e:env-probe");
      await waitForAgentMessage(apiClient, fixture.sessionId, envProbeText(SECOND_VALUE));
      await expect(session.chat.getByText(envProbeText(SECOND_VALUE))).toBeVisible();
      await expect(session.chat.getByText(envProbeText(FIRST_VALUE))).toBeVisible();
    } finally {
      await fixture.cleanup();
    }
  });

  test("runs an agent-requested reload after the turn and continues the agent", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(180_000);
    const fixture = await startEnvironmentReloadTask(
      apiClient,
      seedData,
      "Environment reload agent",
      FIRST_VALUE,
    );
    try {
      const session = await openTaskSession(testPage, fixture.taskId);
      await updateSecretValue(apiClient, fixture.secretId, SECOND_VALUE);
      await expect(testPage.getByTestId("environment-reload-notice")).toHaveAttribute(
        "data-state",
        "stale",
        { timeout: 30_000 },
      );

      await session.sendMessage("/e2e:env-reload-request");
      await waitForAgentMessage(apiClient, fixture.sessionId, "env-reload scheduled");
      const continuation = session.chat.getByText(`Changed variables: ${RELOAD_KEY} (changed)`, {
        exact: false,
      });
      // The continuation message and the agent's reply that quotes it.
      await expect(continuation).toHaveCount(2, { timeout: 60_000 });
      await expect(
        session.chat.getByText(`I've completed the analysis of your request: "Kandev reloaded`, {
          exact: false,
        }),
      ).toBeVisible();

      await session.sendMessage("/e2e:env-probe");
      await waitForAgentMessage(apiClient, fixture.sessionId, envProbeText(SECOND_VALUE));
    } finally {
      await fixture.cleanup();
    }
  });
});
