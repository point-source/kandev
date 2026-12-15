package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/task/models"
)

// Environment status values reported for a live session.
const (
	EnvironmentStatusCurrent = "current"
	EnvironmentStatusStale   = "stale"
	EnvironmentStatusUnknown = "unknown"
	EnvironmentStatusInvalid = "invalid"
)

// EnvironmentStatus compares a live execution's applied configured environment
// with the current configuration. It carries key names only.
type EnvironmentStatus struct {
	Status  string              `json:"status"`
	Changes []runtimeenv.Change `json:"changes,omitempty"`
	Error   string              `json:"error,omitempty"`
}

// environmentScope names the configuration sources that supply bindings to a
// session: attached repositories, the executor profile, and the agent profile.
type environmentScope struct {
	taskID            string
	sessionID         string
	workspaceID       string
	taskEnvironmentID string
	agentProfileID    string
}

func executionEnvironmentScope(execution *AgentExecution) environmentScope {
	agentProfileID := execution.ExecutionProfileID
	if agentProfileID == "" {
		agentProfileID = execution.AgentProfileID
	}
	return environmentScope{
		taskID:            execution.TaskID,
		sessionID:         execution.SessionID,
		workspaceID:       execution.WorkspaceID,
		taskEnvironmentID: execution.TaskEnvironmentID,
		agentProfileID:    agentProfileID,
	}
}

// environmentSources carries profile sources a caller already loaded. A nil
// field is read from storage.
type environmentSources struct {
	executorProfile *models.ExecutorProfile
	agentProfile    *AgentProfileInfo
}

// configuredEnvironmentDefinitions rebuilds the operator-configured binding
// definitions for a scope. Applied and current fingerprints both come from this
// function, so launch-only filtering cannot make them diverge.
func (m *Manager) configuredEnvironmentDefinitions(ctx context.Context, scope environmentScope, loaded ...environmentSources) ([]runtimeenv.Definition, error) {
	var sources environmentSources
	if len(loaded) > 0 {
		sources = loaded[0]
	}
	definitions, err := m.repositoryEnvironmentDefinitions(ctx, scope.taskID, scope.workspaceID)
	if err != nil {
		return nil, err
	}
	executorProfile := sources.executorProfile
	if executorProfile == nil && m.executorProfileReader != nil {
		if profileID := m.terminalExecutorProfileID(ctx, scope.sessionID, scope.taskEnvironmentID); profileID != "" {
			if executorProfile, err = m.executorProfileReader.GetExecutorProfile(ctx, profileID); err != nil {
				return nil, fmt.Errorf("load executor profile: %w", err)
			}
		}
	}
	definitions = append(definitions, executorProfileEnvironmentDefinitionsFromProfile(executorProfile)...)
	agentProfile := sources.agentProfile
	if agentProfile == nil && m.profileResolver != nil && scope.agentProfileID != "" {
		if agentProfile, err = m.profileResolver.ResolveProfile(ctx, scope.agentProfileID); err != nil {
			return nil, fmt.Errorf("load agent profile: %w", err)
		}
	}
	if agentProfile != nil {
		appendProfileDefinitions(&definitions, agentProfile.EnvVars, runtimeenv.OriginAgentProfile)
	}
	return definitions, nil
}

func (m *Manager) configuredEnvironmentFingerprint(ctx context.Context, scope environmentScope) (runtimeenv.Fingerprint, error) {
	definitions, err := m.configuredEnvironmentDefinitions(ctx, scope)
	if err != nil {
		return nil, err
	}
	return runtimeenv.ComputeFingerprint(definitions)
}

// captureAppliedEnvironment records the configured sources that the freshly
// resolved environment of execution came from. A failure leaves the applied
// environment unknown instead of guessing.
func (m *Manager) captureAppliedEnvironment(ctx context.Context, execution *AgentExecution, loaded ...environmentSources) {
	if execution == nil || execution.TaskID == "" {
		return
	}
	definitions, err := m.configuredEnvironmentDefinitions(ctx, executionEnvironmentScope(execution), loaded...)
	var fingerprint runtimeenv.Fingerprint
	if err == nil {
		fingerprint, err = runtimeenv.ComputeFingerprint(definitions)
	}
	if err != nil {
		m.logger.Debug("applied environment is unknown",
			zap.String("session_id", execution.SessionID), zap.Error(err))
		execution.clearAppliedEnvironment()
		return
	}
	execution.setAppliedEnvironment(fingerprint, m.appliedSlotReferences(ctx, execution, definitions, fingerprint))
}

// appliedSlotReferences maps each slot-sourced key to the slot in the task
// workspace and the secret the slot pointed at when the agent received it.
// Resolution returns references only; no secret value is read.
func (m *Manager) appliedSlotReferences(ctx context.Context, execution *AgentExecution, definitions []runtimeenv.Definition, fingerprint runtimeenv.Fingerprint) map[string][]string {
	references := make(map[string][]string)
	for _, definition := range definitions {
		slot := definition.WorkspaceSecretSlotID
		if slot == "" || fingerprint[definition.Key] != runtimeenv.SlotReference(definition.WorkspaceID, slot) {
			continue
		}
		workspaceID, secretID := m.workspaceSlotTarget(ctx, execution, slot)
		keyRefs := []string{runtimeenv.SlotReference(workspaceID, slot)}
		if secretID != "" {
			keyRefs = append(keyRefs, runtimeenv.SecretReference(secretID))
		}
		references[definition.Key] = keyRefs
	}
	return references
}

func (m *Manager) workspaceSlotTarget(ctx context.Context, execution *AgentExecution, slot string) (string, string) {
	slotCtx, operation, err := m.workspaceSlotContext(m.executionSecretContext(ctx, execution))
	if err != nil {
		return execution.WorkspaceID, ""
	}
	if m.workspaceProfileSlotResolver == nil {
		return operation.workspaceID, ""
	}
	secretID, err := m.workspaceProfileSlotResolver(slotCtx, operation.workspaceID, slot)
	if err != nil {
		return operation.workspaceID, ""
	}
	return operation.workspaceID, secretID
}

// EnvironmentStatus reports whether the live execution for sessionID still
// matches current configuration. ok is false when no execution is live.
func (m *Manager) EnvironmentStatus(ctx context.Context, sessionID string) (EnvironmentStatus, bool) {
	execution, exists := m.executionStore.GetBySessionID(sessionID)
	if !exists || execution == nil {
		return EnvironmentStatus{}, false
	}
	applied, valueChanged, known := execution.appliedEnvironmentSnapshot()
	if !known {
		return EnvironmentStatus{Status: EnvironmentStatusUnknown}, true
	}
	current, err := m.configuredEnvironmentFingerprint(ctx, executionEnvironmentScope(execution))
	if err != nil {
		var conflict *runtimeenv.ConflictError
		if errors.As(err, &conflict) {
			return EnvironmentStatus{Status: EnvironmentStatusInvalid, Error: conflict.Error()}, true
		}
		m.logger.Debug("current environment is unavailable",
			zap.String("session_id", sessionID), zap.Error(err))
		return EnvironmentStatus{Status: EnvironmentStatusUnknown}, true
	}
	changes := runtimeenv.DiffFingerprints(applied, current, valueChanged)
	if len(changes) == 0 {
		return EnvironmentStatus{Status: EnvironmentStatusCurrent}, true
	}
	return EnvironmentStatus{Status: EnvironmentStatusStale, Changes: changes}, true
}

// MarkEnvironmentReferencesChanged records that the values behind refs changed
// and returns the sessions whose applied environment uses one of them.
func (m *Manager) MarkEnvironmentReferencesChanged(refs []string) []string {
	if len(refs) == 0 {
		return nil
	}
	sessions := make([]string, 0)
	for _, execution := range m.executionStore.List() {
		if execution != nil && execution.markAppliedReferencesChanged(refs) {
			sessions = append(sessions, execution.SessionID)
		}
	}
	return sessions
}

// LiveEnvironmentSessions returns the sessions that have a live execution.
func (m *Manager) LiveEnvironmentSessions() []string {
	sessions := make([]string, 0)
	for _, execution := range m.executionStore.List() {
		if execution != nil && execution.SessionID != "" && execution.TaskID != "" {
			sessions = append(sessions, execution.SessionID)
		}
	}
	return sessions
}

// launchEnvironmentSources reuses the profiles a launch already resolved, so
// capturing the applied environment adds no profile reads. An unresolved
// executor profile contributed no bindings to the launch.
func launchEnvironmentSources(req *LaunchRequest, profileInfo *AgentProfileInfo) environmentSources {
	sources := environmentSources{executorProfile: &models.ExecutorProfile{}, agentProfile: profileInfo}
	if req != nil && req.ExecutorProfileResolved {
		sources.executorProfile.EnvVars = req.ExecutorProfileEnvVars
	}
	if sources.agentProfile == nil {
		sources.agentProfile = &AgentProfileInfo{}
	}
	return sources
}
