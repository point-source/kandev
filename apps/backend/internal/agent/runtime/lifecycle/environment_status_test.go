package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/kandev/kandev/internal/agent/executor"
	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/task/models"
)

type environmentStatusProfileResolver struct {
	envVars []models.ProfileEnvVar
}

func (r *environmentStatusProfileResolver) ResolveProfile(_ context.Context, profileID string) (*AgentProfileInfo, error) {
	return &AgentProfileInfo{ProfileID: profileID, EnvVars: r.envVars}, nil
}

type environmentStatusFixture struct {
	mgr       *Manager
	reader    *recoveryEnvironmentReader
	profiles  *environmentStatusProfileResolver
	execution *AgentExecution
}

func newEnvironmentStatusFixture(t *testing.T) *environmentStatusFixture {
	t.Helper()
	mgr := newTestManager(t)
	reader := &recoveryEnvironmentReader{
		fakeExecutorProfileReader: fakeExecutorProfileReader{
			session: &models.TaskSession{ID: "session-1", ExecutorProfileID: "executor-profile"},
			profiles: map[string]*models.ExecutorProfile{
				"executor-profile": {ID: "executor-profile", EnvVars: []models.ProfileEnvVar{{Key: "REGION", Value: "eu"}}},
			},
		},
		taskRepositories: []*models.TaskRepository{{TaskID: "task-1", RepositoryID: "repo-1"}},
		repositories: map[string]*models.Repository{"repo-1": {
			ID: "repo-1", WorkspaceID: "ws-1", Name: "web",
			SecretBindings: []models.RepositorySecretBinding{{Key: "NPM_TOKEN", SecretID: "secret-a"}},
		}},
	}
	mgr.SetExecutorProfileReader(reader)
	profiles := &environmentStatusProfileResolver{envVars: []models.ProfileEnvVar{{Key: "AGENT_FLAG", Value: "on"}}}
	mgr.profileResolver = profiles
	execution := &AgentExecution{
		ID: "execution-1", TaskID: "task-1", SessionID: "session-1", WorkspaceID: "ws-1",
		AgentProfileID: "agent-profile",
	}
	if err := mgr.executionStore.Add(execution); err != nil {
		t.Fatalf("add execution: %v", err)
	}
	return &environmentStatusFixture{mgr: mgr, reader: reader, profiles: profiles, execution: execution}
}

func TestEnvironmentStatusUnknownUntilApplied(t *testing.T) {
	f := newEnvironmentStatusFixture(t)

	status, ok := f.mgr.EnvironmentStatus(context.Background(), "session-1")
	if !ok || status.Status != EnvironmentStatusUnknown || len(status.Changes) != 0 {
		t.Fatalf("status = %#v ok=%v, want unknown without changes", status, ok)
	}
	if _, ok := f.mgr.EnvironmentStatus(context.Background(), "missing-session"); ok {
		t.Fatal("status reported for a session without a live execution")
	}
}

func TestEnvironmentStatusTracksConfigurationChangesAndReverts(t *testing.T) {
	f := newEnvironmentStatusFixture(t)
	ctx := context.Background()
	f.mgr.captureAppliedEnvironment(ctx, f.execution)

	if status, _ := f.mgr.EnvironmentStatus(ctx, "session-1"); status.Status != EnvironmentStatusCurrent {
		t.Fatalf("status after capture = %#v, want current", status)
	}

	repo := f.reader.repositories["repo-1"]
	repo.SecretBindings = []models.RepositorySecretBinding{
		{Key: "NPM_TOKEN", SecretID: "secret-b"},
		{Key: "API_KEY", SecretID: "secret-api"},
	}
	f.reader.profiles["executor-profile"].EnvVars = nil
	f.profiles.envVars = []models.ProfileEnvVar{{Key: "AGENT_FLAG", Value: "off"}}

	status, _ := f.mgr.EnvironmentStatus(ctx, "session-1")
	want := []runtimeenv.Change{
		{Key: "AGENT_FLAG", Kind: runtimeenv.ChangeChanged},
		{Key: "API_KEY", Kind: runtimeenv.ChangeAdded},
		{Key: "NPM_TOKEN", Kind: runtimeenv.ChangeChanged},
		{Key: "REGION", Kind: runtimeenv.ChangeRemoved},
	}
	if status.Status != EnvironmentStatusStale || len(status.Changes) != len(want) {
		t.Fatalf("status = %#v, want stale %#v", status, want)
	}
	for i := range want {
		if status.Changes[i] != want[i] {
			t.Fatalf("change[%d] = %#v, want %#v", i, status.Changes[i], want[i])
		}
	}

	repo.SecretBindings = []models.RepositorySecretBinding{{Key: "NPM_TOKEN", SecretID: "secret-a"}}
	f.reader.profiles["executor-profile"].EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "eu"}}
	f.profiles.envVars = []models.ProfileEnvVar{{Key: "AGENT_FLAG", Value: "on"}}
	if status, _ := f.mgr.EnvironmentStatus(ctx, "session-1"); status.Status != EnvironmentStatusCurrent {
		t.Fatalf("status after revert = %#v, want current", status)
	}
}

func TestEnvironmentStatusMarksSecretValueChangesForReferencingSessions(t *testing.T) {
	f := newEnvironmentStatusFixture(t)
	ctx := context.Background()
	f.mgr.captureAppliedEnvironment(ctx, f.execution)

	if sessions := f.mgr.MarkEnvironmentReferencesChanged([]string{runtimeenv.SecretReference("unrelated")}); len(sessions) != 0 {
		t.Fatalf("unrelated secret marked sessions %v", sessions)
	}
	sessions := f.mgr.MarkEnvironmentReferencesChanged([]string{runtimeenv.SecretReference("secret-a")})
	if len(sessions) != 1 || sessions[0] != "session-1" {
		t.Fatalf("marked sessions = %v, want [session-1]", sessions)
	}
	status, _ := f.mgr.EnvironmentStatus(ctx, "session-1")
	if status.Status != EnvironmentStatusStale || len(status.Changes) != 1 ||
		status.Changes[0] != (runtimeenv.Change{Key: "NPM_TOKEN", Kind: runtimeenv.ChangeChanged}) {
		t.Fatalf("status = %#v, want NPM_TOKEN changed", status)
	}
}

func TestEnvironmentStatusReportsInvalidConfigurationWithoutSecretIdentity(t *testing.T) {
	f := newEnvironmentStatusFixture(t)
	ctx := context.Background()
	f.mgr.captureAppliedEnvironment(ctx, f.execution)
	f.reader.profiles["executor-profile"].EnvVars = []models.ProfileEnvVar{{Key: "NPM_TOKEN", SecretID: "secret-z"}}

	status, _ := f.mgr.EnvironmentStatus(ctx, "session-1")
	if status.Status != EnvironmentStatusInvalid || !strings.Contains(status.Error, `"NPM_TOKEN"`) {
		t.Fatalf("status = %#v, want invalid NPM_TOKEN conflict", status)
	}
	if strings.Contains(status.Error, "secret-a") || strings.Contains(status.Error, "secret-z") {
		t.Fatalf("status error leaks secret identity: %q", status.Error)
	}
}

func TestLaunchCapturesAppliedEnvironment(t *testing.T) {
	log := newTestLogger()
	execRegistry := NewExecutorRegistry(log)
	execRegistry.Register(&createInstanceExecutor{
		MockExecutor: MockExecutor{name: executor.NameDocker},
		client:       newReadyAgentctlClient(t, log),
	})
	mgr := NewManager(
		newTestRegistry(), &MockEventBus{}, execRegistry,
		&MockCredentialsManager{}, &MockProfileResolver{}, nil,
		ExecutorFallbackWarn, "", log,
	)
	cleanupManagerStopCh(t, mgr)

	execution, err := mgr.Launch(context.Background(), &LaunchRequest{
		TaskID: "task-env", SessionID: "session-env", AgentProfileID: "profile-1",
		ExecutorType: "local_docker", IsEphemeral: true,
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	defer mgr.RemoveExecution(execution.ID)

	if status, ok := mgr.EnvironmentStatus(context.Background(), "session-env"); !ok || status.Status != EnvironmentStatusCurrent {
		t.Fatalf("status after launch = %#v ok=%v, want current", status, ok)
	}
}

func TestEnvironmentStatusMarksSlotRepointsAndSlotSecretValueChanges(t *testing.T) {
	f := newEnvironmentStatusFixture(t)
	ctx := context.Background()
	f.reader.task = &models.Task{ID: "task-1", WorkspaceID: "ws-1"}
	f.reader.profiles["executor-profile"].EnvVars = []models.ProfileEnvVar{{Key: "GH_TOKEN", WorkspaceSecretSlotID: "slot-gh"}}
	f.mgr.SetWorkspaceProfileSlotResolver(func(_ context.Context, workspaceID, slotID string) (string, error) {
		if workspaceID != "ws-1" || slotID != "slot-gh" {
			t.Fatalf("resolved slot %q in %q", slotID, workspaceID)
		}
		return "secret-slot-target", nil
	})

	ghChanged := runtimeenv.Change{Key: "GH_TOKEN", Kind: runtimeenv.ChangeChanged}
	for _, ref := range []string{
		runtimeenv.SecretReference("secret-slot-target"),
		runtimeenv.SlotReference("ws-1", "slot-gh"),
	} {
		f.mgr.captureAppliedEnvironment(ctx, f.execution)
		if sessions := f.mgr.MarkEnvironmentReferencesChanged([]string{runtimeenv.SlotReference("ws-2", "slot-gh")}); len(sessions) != 0 {
			t.Fatalf("slot in another workspace marked sessions %v", sessions)
		}
		if sessions := f.mgr.MarkEnvironmentReferencesChanged([]string{ref}); len(sessions) != 1 {
			t.Fatalf("reference %q marked sessions %v, want [session-1]", ref, sessions)
		}
		status, _ := f.mgr.EnvironmentStatus(ctx, "session-1")
		if status.Status != EnvironmentStatusStale || len(status.Changes) != 1 || status.Changes[0] != ghChanged {
			t.Fatalf("status after %q = %#v, want GH_TOKEN changed", ref, status)
		}
	}
}
