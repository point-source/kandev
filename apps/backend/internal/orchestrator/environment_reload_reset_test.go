package orchestrator

import (
	"context"
	"testing"

	"github.com/kandev/kandev/internal/task/models"
)

func TestEnvironmentReloadWaitsWhileTaskCleanupIsClaimed(t *testing.T) {
	svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	ctx := context.Background()
	job := &models.TaskResourceCleanupJob{
		ID: "reset-job", OperationID: "task-environment-reset:test", TaskID: "task1",
		Trigger: models.TaskResourceCleanupTriggerReconcile, State: models.TaskResourceCleanupStatePrepared,
		ResourceSnapshot: `{}`,
	}
	if err := repo.CreateTaskResourceCleanupJob(ctx, job); err != nil {
		t.Fatalf("create cleanup job: %v", err)
	}

	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, false); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()
	svc.runPendingEnvironmentReloads(ctx)

	if agents.reloadCount() != 0 {
		t.Fatalf("reload ran %d times during a claimed reset", agents.reloadCount())
	}
	if reload := svc.sessionEnvironmentProjection(ctx, "session1").Reload; reload == nil || !reload.Pending {
		t.Fatalf("reload projection = %#v, want pending", reload)
	}
	if session, err := repo.GetTaskSession(ctx, "session1"); err != nil || session.State != models.TaskSessionStateWaitingForInput {
		t.Fatalf("session state = %v (%v), want waiting for input", session.State, err)
	}

	if err := repo.CompleteTaskResourceCleanupJob(ctx, job.ID, models.TaskResourceCleanupStateCancelled, "", nil); err != nil {
		t.Fatalf("complete cleanup job: %v", err)
	}
	svc.runPendingEnvironmentReloads(ctx)
	if agents.reloadCount() != 1 {
		t.Fatalf("reloads after the reset released = %d, want 1", agents.reloadCount())
	}
}
