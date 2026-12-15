package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/agent/agents"
	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/executors/authmode"
	"github.com/kandev/kandev/internal/task/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
)

func TestReloadAgentEnvironmentUpdatesRetainedRunOverlay(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := f.mgr.SetExecutionEnv(ctx, f.execution.ID, map[string]string{
		"REGION": "eu", "OLD_FLAG": "1", "GIT_TOKEN": "per-run",
	}); err != nil {
		t.Fatalf("SetExecutionEnv: %v", err)
	}
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}}

	if _, err := f.mgr.ReloadAgentEnvironment(ctx, "session-1", EnvironmentReloadRestore); err != nil {
		t.Fatalf("ReloadAgentEnvironment: %v", err)
	}

	if got := f.mock.configuredEnv["REGION"]; got != "us" {
		t.Fatalf("configured REGION = %q, want the reloaded value over the retained overlay", got)
	}
	if _, ok := f.mock.configuredEnv["OLD_FLAG"]; ok || !slices.Equal(f.mock.configuredUnsetEnv, []string{"OLD_FLAG"}) {
		t.Fatalf("configure env = %v unset = %v, want OLD_FLAG removed", f.mock.configuredEnv, f.mock.configuredUnsetEnv)
	}
	if got := f.mock.configuredEnv["GIT_TOKEN"]; got != "per-run" {
		t.Fatalf("per-run GIT_TOKEN = %q, want preserved", got)
	}
	overlay := runtimeEnvFromMetadata(f.execution.MetadataSnapshot())
	if overlay["REGION"] != "us" || overlay["GIT_TOKEN"] != "per-run" {
		t.Fatalf("overlay = %v, want REGION=us and GIT_TOKEN kept", overlay)
	}
	if _, ok := overlay["OLD_FLAG"]; ok {
		t.Fatalf("overlay = %v, want OLD_FLAG removed so a later restart does not restore it", overlay)
	}
}

func TestReloadAgentEnvironmentPreflightFailureKeepsRunOverlay(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	f.mock.supportsUnsetEnv = false
	if err := f.mgr.SetExecutionEnv(context.Background(), f.execution.ID, map[string]string{"REGION": "eu"}); err != nil {
		t.Fatalf("SetExecutionEnv: %v", err)
	}
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}}

	if _, err := f.mgr.ReloadAgentEnvironment(context.Background(), "session-1", EnvironmentReloadRestore); err == nil {
		t.Fatal("reload succeeded against an agentctl without unset support")
	}
	if overlay := runtimeEnvFromMetadata(f.execution.MetadataSnapshot()); overlay["REGION"] != "eu" {
		t.Fatalf("overlay = %v, want it unchanged after a preflight failure", overlay)
	}
}

// sequencedProfileReader returns each listed executor profile once, in order,
// then keeps returning the last one, to simulate edits between reads.
type sequencedProfileReader struct {
	*recoveryEnvironmentReader
	sequence []*models.ExecutorProfile
	reads    int
}

func (r *sequencedProfileReader) GetExecutorProfile(context.Context, string) (*models.ExecutorProfile, error) {
	index := min(r.reads, len(r.sequence)-1)
	r.reads++
	return r.sequence[index], nil
}

func TestReloadAgentEnvironmentRecordsTheReleasedBindings(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	base := []models.ProfileEnvVar{{Key: "REGION", Value: "eu"}, {Key: "OLD_FLAG", Value: "1"}}
	withExtra := append(slices.Clone(base), models.ProfileEnvVar{Key: "EXTRA", Value: "1"})
	reader := &sequencedProfileReader{
		recoveryEnvironmentReader: &recoveryEnvironmentReader{fakeExecutorProfileReader: fakeExecutorProfileReader{
			task:    &models.Task{ID: "task-1", WorkspaceID: "ws-1"},
			session: &models.TaskSession{ID: "session-1", ExecutorProfileID: f.profile.ID},
		}},
		// EXTRA is bound for exactly one read, then unbound again.
		sequence: []*models.ExecutorProfile{
			{ID: f.profile.ID, EnvVars: withExtra},
			{ID: f.profile.ID, EnvVars: base},
		},
	}
	f.mgr.SetExecutorProfileReader(reader)

	if _, err := f.mgr.ReloadAgentEnvironment(ctx, "session-1", EnvironmentReloadRestore); err != nil {
		t.Fatalf("ReloadAgentEnvironment: %v", err)
	}
	if _, released := f.mock.configuredEnv["EXTRA"]; !released {
		t.Fatalf("configured env = %v, want the first read's EXTRA", f.mock.configuredEnv)
	}
	status, _ := f.mgr.EnvironmentStatus(ctx, "session-1")
	if status.Status != EnvironmentStatusStale || !slices.Contains(status.Changes, runtimeenv.Change{Key: "EXTRA", Kind: runtimeenv.ChangeRemoved}) {
		t.Fatalf("status = %#v, want EXTRA reported removed so a reload unsets it", status)
	}
}

func TestCaptureAppliedEnvironmentUsesTheLaunchRepositoryBindings(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	ctx := context.Background()
	released := runtimeenv.Definition{Key: "REPO_TOKEN", Literal: "v1", RepositoryID: "repo-1", Origin: runtimeenv.RepositoryOrigin("app")}
	req := &LaunchRequest{appliedRepositoryDefinitions: []runtimeenv.Definition{released}, appliedRepositoryDefinitionsKnown: true}

	// The repository binding was removed after the launch resolved it.
	f.mgr.captureAppliedEnvironment(ctx, f.execution, launchEnvironmentSources(req, nil))

	status, _ := f.mgr.EnvironmentStatus(ctx, "session-1")
	if !slices.Contains(status.Changes, runtimeenv.Change{Key: "REPO_TOKEN", Kind: runtimeenv.ChangeRemoved}) {
		t.Fatalf("status = %#v, want the released REPO_TOKEN reported removed", status)
	}
}

func TestEnvironmentStatusReadsTheProfileWhileARestartRewritesIt(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			_ = f.mgr.executionStore.WithLock(f.execution.ID, func(current *AgentExecution) {
				current.ExecutionProfileID = "profile-1"
			})
		}
	}()
	for range 200 {
		f.mgr.EnvironmentStatus(context.Background(), "session-1")
	}
	<-done
}

func TestEnvironmentReloadIsUnavailableWithoutARunningAgent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*AgentExecution)
	}{
		{name: "workspace-only helper", mutate: func(e *AgentExecution) { e.AgentCommand = "" }},
		{name: "passthrough without a process", mutate: func(e *AgentExecution) { e.IsPassthrough = true }},
		{name: "agent not initialized", mutate: func(e *AgentExecution) { e.setSessionInitialized(false) }},
		{name: "stopped", mutate: func(e *AgentExecution) { e.Status = v1.AgentStatusStopped }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEnvironmentReloadFixture(t)
			tc.mutate(f.execution)
			if mode := f.mgr.EnvironmentReloadModeForSession(context.Background(), "session-1"); mode != EnvironmentReloadUnavailable {
				t.Fatalf("mode = %q, want unavailable", mode)
			}
			_, err := f.mgr.ReloadAgentEnvironment(context.Background(), "session-1", EnvironmentReloadNewConversation)
			if !errors.Is(err, ErrEnvironmentReloadUnavailable) {
				t.Fatalf("reload error = %v, want unavailable", err)
			}
			if actions := f.mock.getHTTPActions(); slices.Contains(actions, "stop") {
				t.Fatalf("reload touched the agent: %v", actions)
			}
		})
	}
}

func TestReloadAgentEnvironmentRefusesAChangedAuthPolicy(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	// The launch resolved executor auth; the current configuration resolves
	// another mode, which decides which provider keys reach the agent.
	f.execution.AgentAuthMode = authmode.Executor
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}}

	_, err := f.mgr.ReloadAgentEnvironment(context.Background(), "session-1", EnvironmentReloadRestore)
	if !errors.Is(err, ErrEnvironmentReloadAuthChanged) {
		t.Fatalf("reload error = %v, want the auth policy change reported", err)
	}
	if actions := f.mock.getHTTPActions(); slices.Contains(actions, "stop") {
		t.Fatalf("reload touched the agent: %v", actions)
	}
}

func TestReloadAgentEnvironmentRecordsRemovedKeysForHostShells(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}}
	if _, err := f.mgr.ReloadAgentEnvironment(ctx, "session-1", EnvironmentReloadRestore); err != nil {
		t.Fatalf("first reload: %v", err)
	}
	if got := f.execution.RemovedEnvironmentKeys(); !slices.Equal(got, []string{"OLD_FLAG"}) {
		t.Fatalf("removed = %v, want OLD_FLAG", got)
	}

	f.profile.EnvVars = []models.ProfileEnvVar{{Key: "REGION", Value: "us"}, {Key: "OLD_FLAG", Value: "2"}}
	if _, err := f.mgr.ReloadAgentEnvironment(ctx, "session-1", EnvironmentReloadRestore); err != nil {
		t.Fatalf("second reload: %v", err)
	}
	if got := f.execution.RemovedEnvironmentKeys(); len(got) != 0 {
		t.Fatalf("removed = %v, want OLD_FLAG cleared once it is bound again", got)
	}
}

type claudeProfileResolver struct{}

func (claudeProfileResolver) ResolveProfile(_ context.Context, profileID string) (*AgentProfileInfo, error) {
	return &AgentProfileInfo{ProfileID: profileID, ProfileName: "Claude", AgentName: agents.NewClaudeACP().ID()}, nil
}

func TestPlanEnvironmentReloadAppliesTheToolTimeoutFloor(t *testing.T) {
	f := newEnvironmentReloadFixture(t)
	f.mgr.profileResolver = claudeProfileResolver{}
	f.execution.setMetadataValue(MetadataKeyOfflineBudgetMinutes, "1440")

	plan, err := f.mgr.planEnvironmentReload(context.Background(), f.execution)
	if err != nil {
		t.Fatalf("planEnvironmentReload: %v", err)
	}
	defer plan.endCapture()
	if got := plan.env["MCP_TOOL_TIMEOUT"]; got != "87000000" {
		t.Fatalf("MCP_TOOL_TIMEOUT = %q, want the offline-budget floor a launch applies", got)
	}

	f.profile.EnvVars = append(f.profile.EnvVars, models.ProfileEnvVar{Key: "MCP_TOOL_TIMEOUT", Value: "60000"})
	if _, err := f.mgr.planEnvironmentReload(context.Background(), f.execution); !errors.Is(err, ErrToolTimeoutBelowOfflineBudget) {
		t.Fatalf("plan error = %v, want a below-budget timeout rejected before the agent stops", err)
	}
}
