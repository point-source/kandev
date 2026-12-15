package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/agent/runtime/lifecycle"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"github.com/kandev/kandev/internal/orchestrator/dto"
)

type environmentAgentManager struct {
	*mockAgentManager
	mu       sync.Mutex
	statuses map[string]lifecycle.EnvironmentStatus
	marked   [][]string
}

func (m *environmentAgentManager) EnvironmentStatus(_ context.Context, sessionID string) (lifecycle.EnvironmentStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	status, ok := m.statuses[sessionID]
	return status, ok
}

func (m *environmentAgentManager) MarkEnvironmentReferencesChanged(refs []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.marked = append(m.marked, refs)
	return []string{"session-1"}
}

func (m *environmentAgentManager) LiveEnvironmentSessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	sessions := make([]string, 0, len(m.statuses))
	for id := range m.statuses {
		sessions = append(sessions, id)
	}
	return sessions
}

func (m *environmentAgentManager) setStatus(sessionID string, status lifecycle.EnvironmentStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statuses[sessionID] = status
}

func newEnvironmentTestService(t *testing.T) (*Service, *environmentAgentManager, *[]map[string]any) {
	t.Helper()
	log := testLogger()
	eventBus := bus.NewMemoryEventBus(log)
	agents := &environmentAgentManager{
		mockAgentManager: &mockAgentManager{},
		statuses: map[string]lifecycle.EnvironmentStatus{
			"session-1": {Status: lifecycle.EnvironmentStatusCurrent},
		},
	}
	var mu sync.Mutex
	published := make([]map[string]any, 0)
	if _, err := eventBus.Subscribe(events.BuildSessionEnvironmentStatusWildcardSubject(), func(_ context.Context, event *bus.Event) error {
		mu.Lock()
		defer mu.Unlock()
		payload, _ := event.Data.(map[string]any)
		published = append(published, payload)
		return nil
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	svc := &Service{logger: log, eventBus: eventBus, agentManager: agents}
	return svc, agents, &published
}

func TestSessionEnvironmentRefreshPublishesOnlyChangedProjections(t *testing.T) {
	svc, agents, published := newEnvironmentTestService(t)
	ctx := context.Background()

	svc.refreshSessionEnvironments(ctx, nil)
	if len(*published) != 1 {
		t.Fatalf("first refresh published %d events, want 1", len(*published))
	}
	svc.refreshSessionEnvironments(ctx, nil)
	if len(*published) != 1 {
		t.Fatalf("unchanged refresh published again: %d", len(*published))
	}

	agents.setStatus("session-1", lifecycle.EnvironmentStatus{
		Status:  lifecycle.EnvironmentStatusStale,
		Changes: []runtimeenv.Change{{Key: "NPM_TOKEN", Kind: runtimeenv.ChangeChanged}},
	})
	svc.refreshSessionEnvironments(ctx, nil)
	if len(*published) != 2 {
		t.Fatalf("changed refresh published %d events, want 2", len(*published))
	}
	last := (*published)[1]
	if last["session_id"] != "session-1" {
		t.Fatalf("payload session = %v", last["session_id"])
	}
	encoded, _ := json.Marshal(last["environment"])
	if !strings.Contains(string(encoded), `"status":"stale"`) || !strings.Contains(string(encoded), `"key":"NPM_TOKEN"`) {
		t.Fatalf("environment payload = %s", encoded)
	}
}

func TestSessionEnvironmentSecretChangeMarksReferencesWithoutLeakingIdentity(t *testing.T) {
	svc, agents, published := newEnvironmentTestService(t)
	agents.setStatus("session-1", lifecycle.EnvironmentStatus{
		Status:  lifecycle.EnvironmentStatusStale,
		Changes: []runtimeenv.Change{{Key: "NPM_TOKEN", Kind: runtimeenv.ChangeChanged}},
	})

	svc.HandleSecretChanged(context.Background(), "secret-abc")

	if len(agents.marked) != 1 || agents.marked[0][0] != runtimeenv.SecretReference("secret-abc") {
		t.Fatalf("marked refs = %v", agents.marked)
	}
	if len(*published) != 1 {
		t.Fatalf("published %d events, want 1", len(*published))
	}
	encoded, _ := json.Marshal((*published)[0])
	if strings.Contains(string(encoded), "secret-abc") {
		t.Fatalf("event leaks secret id: %s", encoded)
	}
}

func TestSessionEnvironmentSlotChangeMarksSlotReferences(t *testing.T) {
	svc, agents, published := newEnvironmentTestService(t)
	agents.setStatus("session-1", lifecycle.EnvironmentStatus{Status: lifecycle.EnvironmentStatusStale})

	svc.HandleWorkspaceSlotsChanged(context.Background(), "ws-1", []string{"slot-a", "slot-b"})

	want := []string{runtimeenv.SlotReference("ws-1", "slot-a"), runtimeenv.SlotReference("ws-1", "slot-b")}
	if len(agents.marked) != 1 || strings.Join(agents.marked[0], ",") != strings.Join(want, ",") {
		t.Fatalf("marked refs = %q, want %q", agents.marked, want)
	}
	if len(*published) != 1 {
		t.Fatalf("published %d events, want 1", len(*published))
	}
}

func TestSessionEnvironmentProjectionAbsentWithoutLiveExecution(t *testing.T) {
	svc, _, _ := newEnvironmentTestService(t)
	if projection := svc.sessionEnvironmentProjection(context.Background(), "missing"); projection != nil {
		t.Fatalf("projection = %#v, want nil", projection)
	}
}

// An execution that ends (idle suspension, stop) must clear the client's
// projection and the session's last reload result, so a stale action does not
// stay visible and an old result does not follow a replacement execution.
func TestSessionEnvironmentClearsProjectionWhenTheExecutionEnds(t *testing.T) {
	svc, agents, published := newEnvironmentTestService(t)
	ctx := context.Background()
	svc.refreshSessionEnvironments(ctx, nil)
	svc.envReloads.enqueue("session-1", environmentReloadRequest{})
	request, _ := svc.envReloads.begin("session-1")
	svc.envReloads.finish("session-1", request.attempt, &dto.SessionEnvironmentReloadResult{Status: environmentReloadSucceeded})

	agents.mu.Lock()
	delete(agents.statuses, "session-1")
	agents.mu.Unlock()
	svc.pruneEndedSessionEnvironments(ctx, nil)

	if len(*published) != 2 {
		t.Fatalf("published %d events, want the projection then a cleared one", len(*published))
	}
	if cleared := (*published)[1]; cleared["session_id"] != "session-1" || cleared["environment"] != nil {
		t.Fatalf("cleared payload = %#v", cleared)
	}
	if _, _, _, last := svc.envReloads.snapshot("session-1"); last != nil {
		t.Fatalf("last result survived the execution: %#v", last)
	}
	svc.pruneEndedSessionEnvironments(ctx, nil)
	if len(*published) != 2 {
		t.Fatal("an already cleared session was published again")
	}
}
