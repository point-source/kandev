package orchestrator

import (
	"context"
	"errors"
	"sync"
	"testing"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/agent/runtime/lifecycle"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
)

type reloadAgentManager struct {
	*mockAgentManager
	mu      sync.Mutex
	mode    lifecycle.EnvironmentReloadMode
	reloads []lifecycle.EnvironmentReloadMode
	result  lifecycle.EnvironmentReloadResult
	err     error
	status  string
	// ended makes the session's execution no longer live.
	ended bool
	// gate, when set, receives one value as each reload starts and then
	// blocks that reload until the test sends on it again.
	gate chan struct{}
	// onReload runs inside each reload before it returns.
	onReload func()
}

func (m *reloadAgentManager) EnvironmentStatus(context.Context, string) (lifecycle.EnvironmentStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ended {
		return lifecycle.EnvironmentStatus{}, false
	}
	if m.status != "" {
		return lifecycle.EnvironmentStatus{Status: m.status}, true
	}
	return lifecycle.EnvironmentStatus{Status: lifecycle.EnvironmentStatusStale}, true
}

func (m *reloadAgentManager) MarkEnvironmentReferencesChanged([]string) []string { return nil }

func (m *reloadAgentManager) LiveEnvironmentSessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ended {
		return nil
	}
	return []string{"session1"}
}

func (m *reloadAgentManager) EnvironmentReloadModeForSession(context.Context, string) lifecycle.EnvironmentReloadMode {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mode
}

func (m *reloadAgentManager) ReloadAgentEnvironment(_ context.Context, _ string, mode lifecycle.EnvironmentReloadMode) (lifecycle.EnvironmentReloadResult, error) {
	if m.gate != nil {
		m.gate <- struct{}{}
		<-m.gate
	}
	if m.onReload != nil {
		m.onReload()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reloads = append(m.reloads, mode)
	return m.result, m.err
}

func (m *reloadAgentManager) reloadCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reloads)
}

func newEnvironmentReloadTestService(t *testing.T, state models.TaskSessionState) (*Service, *sqliterepo.Repository, *reloadAgentManager) {
	t.Helper()
	repo := setupTestRepo(t)
	seedSession(t, repo, "task1", "session1", "step1")
	seedExecutorRunning(t, repo, "session1", "task1", "execution1")
	if err := repo.UpdateTaskSessionState(context.Background(), "session1", state, ""); err != nil {
		t.Fatalf("set session state: %v", err)
	}
	manager := &reloadAgentManager{
		mockAgentManager: &mockAgentManager{repoForExecutionLookup: repo},
		mode:             lifecycle.EnvironmentReloadRestore,
		result: lifecycle.EnvironmentReloadResult{Changes: []runtimeenv.Change{
			{Key: "NPM_TOKEN", Kind: runtimeenv.ChangeChanged},
		}},
	}
	svc := createTestServiceWithAgent(repo, newQueueTestStepGetter("step1"), newMockTaskRepo(), manager)
	svc.turnService = &repoTurnService{repo: repo}
	t.Cleanup(svc.envReloads.stop)
	return svc, repo, manager
}

func TestEnvironmentReloadRejectsUnavailableAndUnconfirmedRequests(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	ctx := context.Background()

	agents.mode = lifecycle.EnvironmentReloadUnavailable
	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, true); !errors.Is(err, ErrEnvironmentReloadUnavailable) {
		t.Fatalf("unavailable err = %v", err)
	}
	agents.mode = lifecycle.EnvironmentReloadNewConversation
	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, false); !errors.Is(err, ErrEnvironmentReloadConfirmationRequired) {
		t.Fatalf("unconfirmed err = %v", err)
	}
	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginAgent, true); !errors.Is(err, ErrEnvironmentReloadAgentCannotRestore) {
		t.Fatalf("agent new-conversation err = %v", err)
	}
	svc.envReloads.wait()
	if agents.reloadCount() != 0 {
		t.Fatalf("rejected requests reloaded %d times", agents.reloadCount())
	}
}

func TestEnvironmentReloadWaitsForSettledSessionAndCoalesces(t *testing.T) {
	svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateRunning)
	ctx := context.Background()

	for range 2 {
		if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, false); err != nil {
			t.Fatalf("RequestEnvironmentReload: %v", err)
		}
	}
	svc.envReloads.wait()
	svc.runPendingEnvironmentReloads(ctx)
	if agents.reloadCount() != 0 {
		t.Fatalf("busy session reloaded %d times", agents.reloadCount())
	}
	if reload := svc.sessionEnvironmentProjection(ctx, "session1").Reload; reload == nil || !reload.Pending {
		t.Fatalf("reload projection = %#v, want pending", reload)
	}

	if err := repo.UpdateTaskSessionState(ctx, "session1", models.TaskSessionStateWaitingForInput, ""); err != nil {
		t.Fatalf("settle session: %v", err)
	}
	svc.runPendingEnvironmentReloads(ctx)
	svc.runPendingEnvironmentReloads(ctx)

	if agents.reloadCount() != 1 || agents.reloads[0] != lifecycle.EnvironmentReloadRestore {
		t.Fatalf("reloads = %v, want one restore", agents.reloads)
	}
	reload := svc.sessionEnvironmentProjection(ctx, "session1").Reload
	if reload == nil || reload.Pending || reload.LastResult == nil || reload.LastResult.Status != environmentReloadSucceeded ||
		len(reload.LastResult.Changes) != 1 || reload.LastResult.Changes[0].Key != "NPM_TOKEN" {
		t.Fatalf("reload projection = %#v, want succeeded with NPM_TOKEN", reload)
	}
	session, err := repo.GetTaskSession(ctx, "session1")
	if err != nil || session.State != models.TaskSessionStateWaitingForInput {
		t.Fatalf("session state after reload = %v (%v), want waiting for input", session.State, err)
	}
}

func TestEnvironmentReloadRecordsSanitizedFailure(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	agents.err = lifecycle.ErrAgentctlUpgradeRequired
	ctx := context.Background()

	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, false); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()

	reload := svc.sessionEnvironmentProjection(ctx, "session1").Reload
	if reload == nil || reload.LastResult == nil || reload.LastResult.Status != environmentReloadFailed ||
		reload.LastResult.Error != lifecycle.ErrAgentctlUpgradeRequired.Error() {
		t.Fatalf("reload projection = %#v, want failed with upgrade error", reload)
	}
}

func TestEnvironmentReloadConfirmedNewConversationUsesContextReset(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	agents.mode = lifecycle.EnvironmentReloadNewConversation
	ctx := context.Background()

	if err := svc.RequestEnvironmentReload(ctx, "session1", EnvironmentReloadOriginUser, true); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()

	if agents.reloadCount() != 1 || agents.reloads[0] != lifecycle.EnvironmentReloadNewConversation {
		t.Fatalf("reloads = %v, want one new-conversation reload", agents.reloads)
	}
	if svc.isSessionResetInProgress("session1") {
		t.Fatal("reset fence still set after reload")
	}
	reload := svc.sessionEnvironmentProjection(ctx, "session1").Reload
	if reload == nil || reload.LastResult == nil || reload.LastResult.Status != environmentReloadSucceeded {
		t.Fatalf("reload projection = %#v, want succeeded", reload)
	}
}
