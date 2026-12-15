package orchestrator

import (
	"context"
	"encoding/json"
	"sync"

	"go.uber.org/zap"

	agentruntime "github.com/kandev/kandev/internal/agent/runtime"
	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"github.com/kandev/kandev/internal/orchestrator/dto"
)

// SessionEnvironmentReader is implemented by the agent manager adapter. Status
// values contain environment key names only.
type SessionEnvironmentReader interface {
	EnvironmentStatus(ctx context.Context, sessionID string) (agentruntime.EnvironmentStatus, bool)
	MarkEnvironmentReferencesChanged(refs []string) []string
	LiveEnvironmentSessions() []string
}

// sessionEnvironmentTracker remembers the last projection published per
// session so unchanged refreshes stay silent.
type sessionEnvironmentTracker struct {
	mu        sync.Mutex
	published map[string]string
}

func (t *sessionEnvironmentTracker) changed(sessionID, encoded string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.published == nil {
		t.published = make(map[string]string)
	}
	if t.published[sessionID] == encoded {
		return false
	}
	t.published[sessionID] = encoded
	return true
}

// unpublish forgets encoded for sessionID after its delivery failed, so the
// next refresh retries it.
func (t *sessionEnvironmentTracker) unpublish(sessionID, encoded string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.published[sessionID] == encoded {
		delete(t.published, sessionID)
	}
}

// forget drops sessionID and reports whether a projection was published.
func (t *sessionEnvironmentTracker) forget(sessionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, published := t.published[sessionID]
	delete(t.published, sessionID)
	return published
}

// publishedExcept lists published sessions that are not in live.
func (t *sessionEnvironmentTracker) publishedExcept(live map[string]struct{}) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var gone []string
	for sessionID := range t.published {
		if _, ok := live[sessionID]; !ok {
			gone = append(gone, sessionID)
		}
	}
	return gone
}

func (s *Service) environmentReader() (SessionEnvironmentReader, bool) {
	reader, ok := s.agentManager.(SessionEnvironmentReader)
	return reader, ok && reader != nil
}

// sessionEnvironmentProjection returns the environment status of the live
// execution for sessionID, or nil when none is live.
func (s *Service) sessionEnvironmentProjection(ctx context.Context, sessionID string) *dto.SessionEnvironment {
	reader, ok := s.environmentReader()
	if !ok {
		return nil
	}
	status, live := reader.EnvironmentStatus(ctx, sessionID)
	if !live {
		return nil
	}
	projection := &dto.SessionEnvironment{
		Status: status.Status, Error: status.Error, Key: status.Key,
		Reload: s.environmentReloadProjection(ctx, sessionID),
	}
	for _, change := range status.Changes {
		projection.Changes = append(projection.Changes, dto.SessionEnvironmentChange{Key: change.Key, Kind: string(change.Kind)})
	}
	return projection
}

// refreshSessionEnvironments re-evaluates sessionIDs, or every live session
// when sessionIDs is empty, and publishes projections that changed.
func (s *Service) refreshSessionEnvironments(ctx context.Context, sessionIDs []string) {
	reader, ok := s.environmentReader()
	if !ok {
		return
	}
	if len(sessionIDs) == 0 {
		sessionIDs = reader.LiveEnvironmentSessions()
		s.pruneEndedSessionEnvironments(ctx, sessionIDs)
	}
	for _, sessionID := range sessionIDs {
		projection := s.sessionEnvironmentProjection(ctx, sessionID)
		if projection == nil {
			s.clearSessionEnvironment(ctx, sessionID)
			continue
		}
		s.publishSessionEnvironment(ctx, sessionID, projection)
	}
}

// pruneEndedSessionEnvironments clears every published session that has no
// live execution any more. Pass the live sessions when already listed.
func (s *Service) pruneEndedSessionEnvironments(ctx context.Context, liveSessions []string) {
	if liveSessions == nil {
		reader, ok := s.environmentReader()
		if !ok {
			return
		}
		liveSessions = reader.LiveEnvironmentSessions()
	}
	live := make(map[string]struct{}, len(liveSessions))
	for _, sessionID := range liveSessions {
		live[sessionID] = struct{}{}
	}
	for _, sessionID := range s.envTracker.publishedExcept(live) {
		s.clearSessionEnvironment(ctx, sessionID)
	}
}

// clearSessionEnvironment tells clients that sessionID has no live execution
// and drops its reload records, so a later execution starts clean.
func (s *Service) clearSessionEnvironment(ctx context.Context, sessionID string) {
	s.envReloads.forget(sessionID)
	if !s.envTracker.forget(sessionID) || s.eventBus == nil {
		return
	}
	payload := map[string]any{"session_id": sessionID, "environment": nil}
	event := bus.NewEvent(events.SessionEnvironmentStatus, "orchestrator", payload)
	if err := s.eventBus.Publish(ctx, events.BuildSessionEnvironmentStatusSubject(sessionID), event); err != nil {
		s.logger.Warn("failed to publish cleared session environment",
			zap.String("session_id", sessionID), zap.Error(err))
	}
}

func (s *Service) publishSessionEnvironment(ctx context.Context, sessionID string, projection *dto.SessionEnvironment) {
	encoded, err := json.Marshal(projection)
	if err != nil || !s.envTracker.changed(sessionID, string(encoded)) || s.eventBus == nil {
		return
	}
	payload := map[string]any{"session_id": sessionID, "environment": projection}
	event := bus.NewEvent(events.SessionEnvironmentStatus, "orchestrator", payload)
	if err := s.eventBus.Publish(ctx, events.BuildSessionEnvironmentStatusSubject(sessionID), event); err != nil {
		s.logger.Warn("failed to publish session environment status",
			zap.String("session_id", sessionID), zap.Error(err))
		s.envTracker.unpublish(sessionID, string(encoded))
	}
}

// HandleSecretChanged marks live sessions whose applied environment uses the
// secret and publishes their updated status. It never publishes the ID.
func (s *Service) HandleSecretChanged(ctx context.Context, secretID string) {
	if secretID == "" {
		return
	}
	s.markEnvironmentReferences(ctx, []string{runtimeenv.SecretReference(secretID)})
}

// HandleAgentProfileChanged rechecks every live session's environment, since
// any of them may use the changed profile's environment bindings.
func (s *Service) HandleAgentProfileChanged(ctx context.Context, _ string) {
	s.refreshSessionEnvironments(ctx, nil)
}

// HandleWorkspaceSlotsChanged marks live sessions whose applied environment
// uses one of the workspace's patched secret slots.
func (s *Service) HandleWorkspaceSlotsChanged(ctx context.Context, workspaceID string, slotIDs []string) {
	refs := make([]string, 0, len(slotIDs))
	for _, slotID := range slotIDs {
		refs = append(refs, runtimeenv.SlotReference(workspaceID, slotID))
	}
	s.markEnvironmentReferences(ctx, refs)
}

func (s *Service) markEnvironmentReferences(ctx context.Context, refs []string) {
	reader, ok := s.environmentReader()
	if !ok || len(refs) == 0 {
		return
	}
	if sessions := reader.MarkEnvironmentReferencesChanged(refs); len(sessions) > 0 {
		s.refreshSessionEnvironments(ctx, sessions)
	}
}

func (s *Service) subscribeSessionEnvironmentEvents() {
	if s.eventBus == nil {
		return
	}
	refresh := func(ctx context.Context, _ *bus.Event) error {
		s.refreshSessionEnvironments(ctx, nil)
		return nil
	}
	for _, subject := range []string{events.RepositoryUpdated, events.ExecutorProfileUpdated} {
		if _, err := s.eventBus.Subscribe(subject, refresh); err != nil {
			s.logger.Error("failed to subscribe to environment configuration events",
				zap.String("subject", subject), zap.Error(err))
		}
	}
}
