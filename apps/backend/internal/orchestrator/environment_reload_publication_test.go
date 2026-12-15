package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"github.com/kandev/kandev/internal/task/models"
)

func TestSessionEnvironmentTrackerRetriesAFailedPublication(t *testing.T) {
	var tracker sessionEnvironmentTracker
	if !tracker.changed("s1", "a") {
		t.Fatal("first projection was not new")
	}
	tracker.unpublish("s1", "b")
	if tracker.changed("s1", "a") {
		t.Fatal("unpublishing another projection dropped the delivered one")
	}
	tracker.unpublish("s1", "a")
	if !tracker.changed("s1", "a") {
		t.Fatal("a projection whose delivery failed was suppressed on retry")
	}
}

// Clients see a reload as running while it runs, not only queued then done.
func TestEnvironmentReloadPublishesTheRunningAttempt(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	svc.eventBus = bus.NewMemoryEventBus(testLogger())
	var mu sync.Mutex
	var payloads []string
	if _, err := svc.eventBus.Subscribe(events.BuildSessionEnvironmentStatusWildcardSubject(), func(_ context.Context, event *bus.Event) error {
		encoded, _ := json.Marshal(event.Data)
		mu.Lock()
		defer mu.Unlock()
		payloads = append(payloads, string(encoded))
		return nil
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	agents.gate = make(chan struct{})
	if err := svc.RequestEnvironmentReload(context.Background(), "session1", EnvironmentReloadOriginUser, false); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	<-agents.gate // the reload is running
	mu.Lock()
	sawRunning := false
	for _, payload := range payloads {
		sawRunning = sawRunning || strings.Contains(payload, `"running":true`)
	}
	mu.Unlock()
	agents.gate <- struct{}{}
	svc.envReloads.wait()
	if !sawRunning {
		t.Fatalf("no running projection was published before the reload finished: %v", payloads)
	}
}
