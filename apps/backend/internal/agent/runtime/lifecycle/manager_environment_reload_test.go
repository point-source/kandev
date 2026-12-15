package lifecycle

import (
	"context"
	"slices"
	"testing"
	"time"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/task/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
)

type environmentReloadFixture struct {
	mgr       *Manager
	mock      *restartMockAgentctlServer
	profile   *models.ExecutorProfile
	execution *AgentExecution
}

func newEnvironmentReloadFixture(t *testing.T) *environmentReloadFixture {
	t.Helper()
	mgr := newTestManager(t)
	profile := &models.ExecutorProfile{ID: "executor-profile", EnvVars: []models.ProfileEnvVar{
		{Key: "REGION", Value: "eu"}, {Key: "OLD_FLAG", Value: "1"},
	}}
	mgr.SetExecutorProfileReader(&recoveryEnvironmentReader{
		fakeExecutorProfileReader: fakeExecutorProfileReader{
			task:     &models.Task{ID: "task-1", WorkspaceID: "ws-1"},
			session:  &models.TaskSession{ID: "session-1", ExecutorProfileID: profile.ID},
			profiles: map[string]*models.ExecutorProfile{profile.ID: profile},
		},
	})
	mock := newRestartMockAgentctlServer(t, false, false)
	mock.supportsSessionLoad = true
	mock.supportsUnsetEnv = true
	mock.newModelState = restartDefaultModelState()
	client := createTestClient(t, mock.server.URL)
	t.Cleanup(client.Close)
	execution := &AgentExecution{
		ID: "exec-1", TaskID: "task-1", SessionID: "session-1", WorkspaceID: "ws-1",
		AgentProfileID: "profile-1", ACPSessionID: "acp-conversation",
		AgentCommand: "auggie --model test", Status: v1.AgentStatusReady, WorkspacePath: "/workspace",
		agentctl: client, promptDoneCh: make(chan PromptCompletionSignal, 1),
	}
	execution.setRuntimeEnvironment(map[string]string{"REGION": "eu", "OLD_FLAG": "1", "KANDEV_TASK_ID": "task-1"})
	if err := mgr.executionStore.Add(execution); err != nil {
		t.Fatalf("add execution: %v", err)
	}
	mgr.captureAppliedEnvironment(context.Background(), execution)
	return &environmentReloadFixture{mgr: mgr, mock: mock, profile: profile, execution: execution}
}

func TestReloadAgentEnvironmentRestoresConversationWithCurrentEnvironment(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	result, err := f.mgr.ReloadAgentEnvironment(ctx, "session-1", EnvironmentReloadRestore)
	if err != nil {
		t.Fatalf("ReloadAgentEnvironment: %v", err)
	}

	wantChanges := []runtimeenv.Change{
		{Key: "OLD_FLAG", Kind: runtimeenv.ChangeRemoved},
		{Key: "REGION", Kind: runtimeenv.ChangeChanged},
	}
	if !slices.Equal(result.Changes, wantChanges) {
		t.Fatalf("changes = %#v, want %#v", result.Changes, wantChanges)
	}
	if got := f.mock.configuredEnv["REGION"]; got != "us" {
		t.Fatalf("configured REGION = %q, want us", got)
	}
	if _, ok := f.mock.configuredEnv["OLD_FLAG"]; ok || !slices.Equal(f.mock.configuredUnsetEnv, []string{"OLD_FLAG"}) {
		t.Fatalf("configure env = %v unset = %v, want OLD_FLAG removed", f.mock.configuredEnv, f.mock.configuredUnsetEnv)
	}
	if got := f.mock.configuredEnv["KANDEV_TASK_ID"]; got != "task-1" {
		t.Fatalf("per-launch value KANDEV_TASK_ID = %q, want preserved", got)
	}
	if !slices.Equal(f.mock.loadedSessionIDs, []string{"acp-conversation"}) {
		t.Fatalf("loaded sessions = %v, want the saved conversation", f.mock.loadedSessionIDs)
	}
	if slices.Contains(f.mock.getWSActions(), "agent.session.new") {
		t.Fatalf("restore issued session/new: %v", f.mock.getWSActions())
	}
	if f.execution.ACPSessionID != "acp-conversation" || f.execution.Status != v1.AgentStatusReady {
		t.Fatalf("execution = %q %q, want same conversation and ready", f.execution.ACPSessionID, f.execution.Status)
	}
	if env := f.execution.RuntimeEnvironment(); env["REGION"] != "us" {
		t.Fatalf("runtime snapshot = %v, want REGION=us", env)
	}
	if status, _ := f.mgr.EnvironmentStatus(ctx, "session-1"); status.Status != EnvironmentStatusCurrent {
		t.Fatalf("status after reload = %#v, want current", status)
	}
	for _, event := range f.mgr.eventBus.(*MockEventBus).PublishedEvents {
		if event.Type == events.AgentContextReset {
			t.Fatal("restore reload published a context reset")
		}
	}
}

func TestReloadAgentEnvironmentPreflightFailureLeavesAgentRunning(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	f.mock.supportsUnsetEnv = false
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}}

	_, err := f.mgr.ReloadAgentEnvironment(context.Background(), "session-1", EnvironmentReloadRestore)
	if err == nil {
		t.Fatal("reload succeeded against an agentctl without unset support")
	}
	if actions := f.mock.getHTTPActions(); slices.Contains(actions, "stop") || slices.Contains(actions, "configure") {
		t.Fatalf("preflight failure touched the agent: %v", actions)
	}
	if env := f.execution.RuntimeEnvironment(); env["REGION"] != "eu" || env["OLD_FLAG"] != "1" {
		t.Fatalf("runtime snapshot changed on failure: %v", env)
	}
}

func TestReloadAgentEnvironmentNewConversationResetsContext(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}, {Key: "OLD_FLAG", Value: "1"}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if _, err := f.mgr.ReloadAgentEnvironment(ctx, "session-1", EnvironmentReloadNewConversation); err != nil {
		t.Fatalf("ReloadAgentEnvironment: %v", err)
	}
	if len(f.mock.loadedSessionIDs) != 0 || !slices.Contains(f.mock.getWSActions(), "agent.session.new") {
		t.Fatalf("new conversation reload ws actions = %v loaded = %v", f.mock.getWSActions(), f.mock.loadedSessionIDs)
	}
	if f.mock.configuredEnv["REGION"] != "us" {
		t.Fatalf("configured env = %v", f.mock.configuredEnv)
	}
}
