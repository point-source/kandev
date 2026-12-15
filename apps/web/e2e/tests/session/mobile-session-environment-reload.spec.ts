import { expect, test } from "../../fixtures/test-base";
import { openTaskSession, waitForAgentMessage } from "../../helpers/session";
import {
  envProbeText,
  RELOAD_KEY,
  startEnvironmentReloadTask,
  updateSecretValue,
} from "../../helpers/environment-reload";

const FIRST_VALUE = "e2e-mobile-reload-first-value";
const SECOND_VALUE = "e2e-mobile-reload-second-value";

test("phone reloads a stale environment from the composer notice", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  test.setTimeout(180_000);
  const fixture = await startEnvironmentReloadTask(
    apiClient,
    seedData,
    "Mobile environment reload",
    FIRST_VALUE,
  );
  try {
    const session = await openTaskSession(testPage, fixture.taskId);
    await updateSecretValue(apiClient, fixture.secretId, SECOND_VALUE);

    const notice = testPage.getByTestId("environment-reload-notice");
    await expect(notice).toHaveAttribute("data-state", "stale", { timeout: 30_000 });
    await expect(notice.getByTestId("environment-changes")).toContainText(RELOAD_KEY);
    const action = notice.getByTestId("environment-reload-action");
    const box = await action.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.height).toBeGreaterThanOrEqual(44);
    const overflow = await testPage.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);

    await action.tap();
    await expect(notice).toHaveAttribute("data-state", "succeeded", { timeout: 60_000 });

    await session.sendMessageViaButton("/e2e:env-probe");
    await waitForAgentMessage(apiClient, fixture.sessionId, envProbeText(SECOND_VALUE));
    await expect(session.chat.getByText(envProbeText(FIRST_VALUE))).toBeVisible();
  } finally {
    await fixture.cleanup();
  }
});
