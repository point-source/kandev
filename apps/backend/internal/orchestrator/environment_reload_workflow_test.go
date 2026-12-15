package orchestrator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/agent/runtime/lifecycle"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/orchestrator/executor"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
)

func capturePrompts(t *testing.T, svc *Service, repo *sqliterepo.Repository, agents *reloadAgentManager) <-chan string {
	t.Helper()
	agents.isAgentRunning = true
	svc.executor = withTestCapabilities(executor.NewExecutor(agents, repo, testLogger(), executor.ExecutorConfig{}))
	prompts := make(chan string, 4)
	agents.promptAgentFunc = func(_ context.Context, _ string, prompt string, _ []v1.MessageAttachment, _ bool) (*executor.PromptResult, error) {
		prompts <- prompt
		return &executor.PromptResult{StopReason: "end_turn"}, nil
	}
	return prompts
}

func awaitPrompt(t *testing.T, prompts <-chan string) string {
	t.Helper()
	select {
	case prompt := <-prompts:
		return prompt
	case <-time.After(5 * time.Second):
		t.Fatal("no continuation prompt was delivered")
		return ""
	}
}

func TestAgentEnvironmentReloadRepliesWithoutSchedulingWhenNothingToDo(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateRunning)
	ctx := context.Background()

	agents.status = lifecycle.EnvironmentStatusCurrent
	reply, err := svc.RequestAgentEnvironmentReload(ctx, "task1", "session1")
	if err != nil || reply.Status != AgentEnvironmentReloadCurrent || !strings.Contains(reply.Message, "bind a secret") {
		t.Fatalf("current reply = %#v (%v)", reply, err)
	}

	agents.status = lifecycle.EnvironmentStatusStale
	agents.mode = lifecycle.EnvironmentReloadNewConversation
	reply, err = svc.RequestAgentEnvironmentReload(ctx, "task1", "session1")
	if err != nil || reply.Status != AgentEnvironmentReloadRefused || !strings.Contains(reply.Message, "cannot restore") {
		t.Fatalf("cannot-restore reply = %#v (%v)", reply, err)
	}
	if svc.envReloads.hasPending("session1") {
		t.Fatal("a refused or no-op request must not schedule a reload")
	}

	if _, err := svc.RequestAgentEnvironmentReload(ctx, "other-task", "session1"); err == nil {
		t.Fatal("a session outside the calling task must be rejected")
	}
}

func TestEnvironmentReloadWorkflowHoldsTurnCompleteAndContinuesAgent(t *testing.T) {
	svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateRunning)
	prompts := capturePrompts(t, svc, repo, agents)
	ctx := context.Background()

	reply, err := svc.RequestAgentEnvironmentReload(ctx, "task1", "session1")
	if err != nil || reply.Status != AgentEnvironmentReloadScheduled || !strings.Contains(reply.Message, "after your current turn") {
		t.Fatalf("scheduled reply = %#v (%v)", reply, err)
	}
	svc.envReloads.wait()
	if agents.reloadCount() != 0 {
		t.Fatal("reload ran before the turn ended")
	}

	session, _ := repo.GetTaskSession(ctx, "session1")
	if !svc.turnCompleteBlockedByEnvironmentReload(ctx, "task1", "session1", session) {
		t.Fatal("turn completion must be held while an agent-requested reload is pending")
	}
	svc.envReloads.wait()
	svc.runPendingEnvironmentReloads(ctx)

	if agents.reloadCount() != 1 {
		t.Fatalf("reloads = %d, want 1", agents.reloadCount())
	}
	prompt := awaitPrompt(t, prompts)
	if !strings.Contains(prompt, "NPM_TOKEN") || !strings.Contains(prompt, "reloaded") {
		t.Fatalf("continuation prompt = %q", prompt)
	}
	session, _ = repo.GetTaskSession(ctx, "session1")
	if svc.turnCompleteBlockedByEnvironmentReload(ctx, "task1", "session1", session) {
		t.Fatal("the continuation turn must complete under normal workflow rules")
	}
}

func TestEnvironmentReloadWorkflowReportsBlockedReloadToAgent(t *testing.T) {
	svc, repo, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	prompts := capturePrompts(t, svc, repo, agents)
	agents.err = lifecycle.ErrProfileSecretUnavailable
	ctx := context.Background()

	if _, err := svc.RequestAgentEnvironmentReload(ctx, "task1", "session1"); err != nil {
		t.Fatalf("RequestAgentEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()

	prompt := awaitPrompt(t, prompts)
	if !strings.Contains(prompt, "could not reload") || !strings.Contains(prompt, "previous environment") ||
		strings.Contains(prompt, lifecycle.ErrProfileSecretUnavailable.Error()) {
		t.Fatalf("blocked continuation prompt = %q", prompt)
	}
	select {
	case extra := <-prompts:
		t.Fatalf("unexpected second prompt %q", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func environmentReloadTurnCompleteSteps() *mockStepGetter {
	stepGetter := newMockStepGetter()
	stepGetter.steps["step1"] = &wfmodels.WorkflowStep{
		ID: "step1", WorkflowID: "wf1", Name: "Step 1", Position: 0,
		Events: wfmodels.StepEvents{
			OnTurnComplete: []wfmodels.OnTurnCompleteAction{{Type: wfmodels.OnTurnCompleteMoveToNext}},
		},
	}
	stepGetter.steps["step2"] = &wfmodels.WorkflowStep{ID: "step2", WorkflowID: "wf1", Name: "Step 2", Position: 1}
	return stepGetter
}

func TestTurnCompleteBlockedByAgentEnvironmentReload(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	seedSession(t, repo, "t1", "s1", "step1")
	signal := models.PendingStepCompletionSignal{
		StepID: "step1", Source: models.StepCompletionSourceAgent, Summary: "done", SignaledAt: time.Now().UTC(),
	}
	if err := repo.SetSessionMetadataKey(ctx, "s1", models.SessionMetaKeyPendingStepCompletion, signal); err != nil {
		t.Fatalf("seed signal: %v", err)
	}

	legacy := createTestService(repo, environmentReloadTurnCompleteSteps(), newMockTaskRepo())
	t.Cleanup(legacy.envReloads.stop)
	legacy.envReloads.enqueue("s1", EnvironmentReloadOriginAgent, false, authn.Identity{}, false)
	task, _ := repo.GetTask(ctx, "t1")
	session, _ := repo.GetTaskSession(ctx, "s1")
	if legacy.processOnTurnComplete(ctx, task, session) {
		t.Fatal("legacy on_turn_complete must wait for the agent-requested reload")
	}

	engine := createEngineService(t, repo, environmentReloadTurnCompleteSteps(), &mockAgentManager{})
	t.Cleanup(engine.envReloads.stop)
	engine.envReloads.enqueue("s1", EnvironmentReloadOriginAgent, false, authn.Identity{}, false)
	session, _ = repo.GetTaskSession(ctx, "s1")
	if engine.processOnTurnCompleteViaEngine(ctx, "t1", session) {
		t.Fatal("engine on_turn_complete must wait for the agent-requested reload")
	}

	session, _ = repo.GetTaskSession(ctx, "s1")
	if _, has := models.LoadPendingStepSignal(session.Metadata); !has {
		t.Fatal("the pending step signal must survive for the continuation turn")
	}
	if updated, _ := repo.GetTask(ctx, "t1"); updated.WorkflowStepID != "step1" {
		t.Fatalf("workflow step moved to %q during the reload", updated.WorkflowStepID)
	}

	user := createTestService(repo, environmentReloadTurnCompleteSteps(), newMockTaskRepo())
	t.Cleanup(user.envReloads.stop)
	user.envReloads.enqueue("s1", EnvironmentReloadOriginUser, false, authn.Identity{}, false)
	if user.turnCompleteBlockedByEnvironmentReload(ctx, "t1", "s1", session) {
		t.Fatal("a user-requested reload adds no workflow barrier")
	}
}
