package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.uber.org/zap"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/executors/authmode"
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
	// Key names the conflicting key of an invalid environment.
	Key string `json:"key,omitempty"`
}

// environmentScope names the configuration sources that supply bindings to a
// session: attached repositories, the executor profile, and the agent profile.
type environmentScope struct {
	// execution supplies the launch auth policy that drops provider keys.
	execution         *AgentExecution
	taskID            string
	sessionID         string
	workspaceID       string
	taskEnvironmentID string
	agentProfileID    string
}

// executionEnvironmentScope reads the execution's scope. A restart rewrites
// ExecutionProfileID under the store lock, so a registered execution is read
// under the store read lock.
func (m *Manager) executionEnvironmentScope(execution *AgentExecution) environmentScope {
	var agentProfileID string
	read := func(current *AgentExecution) {
		agentProfileID = firstNonEmpty(current.ExecutionProfileID, current.AgentProfileID)
	}
	if err := m.executionStore.WithRLock(execution.ID, read); err != nil {
		read(execution)
	}
	return environmentScope{
		execution:         execution,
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
	// repositories replaces the repository binding read when repositoriesKnown.
	repositories      []runtimeenv.Definition
	repositoriesKnown bool
}

// repositoryDefinitions returns the repository-bound definitions.
func repositoryDefinitions(definitions []runtimeenv.Definition) []runtimeenv.Definition {
	var repositories []runtimeenv.Definition
	for _, definition := range definitions {
		if runtimeenv.IsRepositoryOrigin(definition.Origin) {
			repositories = append(repositories, definition)
		}
	}
	return repositories
}

// configuredEnvironmentDefinitions rebuilds the operator-configured binding
// definitions for a scope. Applied and current fingerprints both come from this
// function, so launch-only filtering cannot make them diverge.
func (m *Manager) configuredEnvironmentDefinitions(ctx context.Context, scope environmentScope, loaded ...environmentSources) ([]runtimeenv.Definition, error) {
	var sources environmentSources
	if len(loaded) > 0 {
		sources = loaded[0]
	}
	definitions := slices.Clone(sources.repositories)
	if !sources.repositoriesKnown {
		var err error
		if definitions, err = m.repositoryEnvironmentDefinitions(ctx, scope.taskID, scope.workspaceID); err != nil {
			return nil, err
		}
	}
	executorProfile := sources.executorProfile
	var err error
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
	if scope.execution != nil && scope.execution.preferredShellEnvironment() != nil {
		definitions = withoutPreferredShellProfileDefinitions(definitions)
	}
	return m.withoutLaunchDroppedProviderDefinitions(scope.execution, definitions)
}

// withoutLaunchDroppedProviderDefinitions removes provider bindings that
// launch drops for the execution's auth policy, so they never mark it stale.
func (m *Manager) withoutLaunchDroppedProviderDefinitions(execution *AgentExecution, definitions []runtimeenv.Definition) ([]runtimeenv.Definition, error) {
	if execution == nil || (execution.LLMProxy == nil && execution.AgentAuthMode != authmode.Executor) {
		return definitions, nil
	}
	agentConfig, err := m.getAgentConfigForExecution(execution)
	if err != nil {
		return nil, fmt.Errorf("load agent config: %w", err)
	}
	if execution.LLMProxy != nil {
		return filterProxyProviderDefinitions(definitions,
			agentProviderEnvKeysForPolicy(agentConfig, execution.AgentAuthMode, execution.LLMProxy, nil)), nil
	}
	return filterExecutorModeProviderDefinitions(definitions, agentConfig), nil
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
	readAt, end := m.envChanges.begin()
	defer end()
	m.captureAppliedEnvironmentSince(ctx, execution, readAt, loaded...)
}

// captureAppliedEnvironmentSince records the applied environment of values
// read after change epoch readAt.
func (m *Manager) captureAppliedEnvironmentSince(ctx context.Context, execution *AgentExecution, readAt uint64, loaded ...environmentSources) {
	if execution == nil || execution.TaskID == "" {
		return
	}
	definitions, err := m.configuredEnvironmentDefinitions(ctx, m.executionEnvironmentScope(execution), loaded...)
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
	references := m.appliedSlotReferences(ctx, execution, definitions, fingerprint)
	execution.setAppliedEnvironment(fingerprint, references, readAt, m.envChanges.since(readAt))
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
	current, err := m.configuredEnvironmentFingerprint(ctx, m.executionEnvironmentScope(execution))
	if err != nil {
		var conflict *runtimeenv.ConflictError
		if errors.As(err, &conflict) {
			return EnvironmentStatus{Status: EnvironmentStatusInvalid, Error: conflict.Error(), Key: conflict.Key}, true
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
	epoch := m.envChanges.record(refs)
	sessions := make([]string, 0)
	for _, execution := range m.executionStore.List() {
		if execution != nil && execution.markAppliedReferencesChanged(refs, epoch) {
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
	if req != nil && req.appliedRepositoryDefinitionsKnown {
		sources.repositories = req.appliedRepositoryDefinitions
		sources.repositoriesKnown = true
	}
	if sources.agentProfile == nil {
		sources.agentProfile = &AgentProfileInfo{}
	}
	return sources
}
