package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"go.uber.org/zap"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	agentctltypes "github.com/kandev/kandev/internal/agentctl/types"
)

// EnvironmentReloadMode selects how the restarted agent continues.
type EnvironmentReloadMode string

const (
	// EnvironmentReloadRestore restores the current conversation natively.
	EnvironmentReloadRestore EnvironmentReloadMode = "restore"
	// EnvironmentReloadNewConversation starts a new conversation.
	EnvironmentReloadNewConversation EnvironmentReloadMode = "new_conversation"
	// EnvironmentReloadUnavailable means the session cannot be reloaded in place.
	EnvironmentReloadUnavailable EnvironmentReloadMode = "unavailable"
)

var (
	// ErrEnvironmentReloadUnavailable reports a session without a reloadable agent.
	ErrEnvironmentReloadUnavailable = errors.New("environment reload is unavailable for this session")
	// ErrAgentctlUpgradeRequired reports a helper that cannot remove keys.
	ErrAgentctlUpgradeRequired = errors.New("the runtime helper must be upgraded to remove environment variables")
	// ErrEnvironmentReloadRestoreFailed reports a restarted agent whose
	// conversation could not be restored. The saved conversation is kept.
	ErrEnvironmentReloadRestoreFailed = errors.New("the agent restarted but could not restore the conversation")
	// ErrEnvironmentReloadRestartFailed reports a new-conversation reload that
	// stopped the agent and could not start it again.
	ErrEnvironmentReloadRestartFailed = errors.New("the agent stopped but could not start with the new environment")
	// ErrEnvironmentReloadAuthChanged reports an environment that changes how
	// the agent authenticates to its provider, which only a fresh launch applies.
	ErrEnvironmentReloadAuthChanged = errors.New("the current environment changes how the agent signs in to its provider")
)

// EnvironmentReloadResult lists the configured keys the reload changed.
type EnvironmentReloadResult struct {
	Changes []runtimeenv.Change
}

// EnvironmentReloadModeForSession reports how a live session can reload.
func (m *Manager) EnvironmentReloadModeForSession(ctx context.Context, sessionID string) EnvironmentReloadMode {
	execution, ok := m.reloadableAgentExecution(sessionID)
	if !ok {
		return EnvironmentReloadUnavailable
	}
	agentConfig, _, err := m.getAgentConfigAndProfileForExecution(ctx, execution)
	if err != nil || agentConfig == nil || agentConfig.Runtime() == nil {
		return EnvironmentReloadUnavailable
	}
	session := agentConfig.Runtime().SessionConfig
	if session.NativeSessionResume && session.SupportsRecovery() && agentNegotiatedConversationRestore(execution) {
		return EnvironmentReloadRestore
	}
	return EnvironmentReloadNewConversation
}

// reloadableAgentExecution returns the session's execution when it runs an
// initialized ACP agent process that a reload can restart. Workspace-only,
// passthrough, and ended executions cannot reload.
func (m *Manager) reloadableAgentExecution(sessionID string) (*AgentExecution, bool) {
	execution, ok := m.executionStore.GetBySessionID(sessionID)
	if !ok || execution == nil {
		return nil, false
	}
	reloadable := false
	if err := m.executionStore.WithRLock(execution.ID, func(current *AgentExecution) {
		reloadable = current.TaskID != "" && current.AgentCommand != "" && !current.IsPassthrough &&
			current.PassthroughProcessID == "" && !isTerminalStatus(current.Status)
	}); err != nil || !reloadable || !execution.isSessionInitialized() {
		return nil, false
	}
	return execution, true
}

// agentNegotiatedConversationRestore reports whether the running agent
// negotiated session/load or session/resume at initialize. A restart can only
// restore the conversation through one of them.
func agentNegotiatedConversationRestore(execution *AgentExecution) bool {
	client, release := execution.AcquireAgentCtlClient()
	defer release()
	return client != nil && (client.SupportsSessionLoad() || client.SupportsSessionResume())
}

// environmentReloadPlan is the preflighted replacement environment.
type environmentReloadPlan struct {
	env         map[string]string
	unset       []string
	fingerprint runtimeenv.Fingerprint
	references  map[string][]string
	changes     []runtimeenv.Change
	readAt      uint64
	// endCapture ends the change-log capture begun before the read.
	endCapture func()
	// overlay replaces the retained SetExecutionEnv overlay, which a restart
	// merges over env. Nil when the execution has none.
	overlay map[string]string
}

// ReloadAgentEnvironment restarts only the agent process of the session's live
// execution with the current configured environment. The agentctl instance,
// workspace, and workspace processes stay running. In restore mode the agent
// resumes the same conversation; otherwise it starts a new one.
func (m *Manager) ReloadAgentEnvironment(ctx context.Context, sessionID string, mode EnvironmentReloadMode) (EnvironmentReloadResult, error) {
	execution, ok := m.reloadableAgentExecution(sessionID)
	if !ok {
		return EnvironmentReloadResult{}, ErrEnvironmentReloadUnavailable
	}
	ctx, err := m.sessionManager.admitExecutorPrompt(ctx, execution)
	if err != nil {
		return EnvironmentReloadResult{}, err
	}
	execution.remoteInstanceLifecycleMu.Lock()
	defer execution.remoteInstanceLifecycleMu.Unlock()
	if current, exists := m.executionStore.Get(execution.ID); !exists || current != execution {
		return EnvironmentReloadResult{}, ErrEnvironmentReloadUnavailable
	}
	release, err := execution.acquireContextResetExclusive(ctx)
	if err != nil {
		return EnvironmentReloadResult{}, err
	}
	defer release()

	restoreSessionID := ""
	if mode == EnvironmentReloadRestore {
		if restoreSessionID = execution.ACPSessionID; restoreSessionID == "" {
			return EnvironmentReloadResult{}, ErrEnvironmentReloadUnavailable
		}
	}
	plan, err := m.planEnvironmentReload(ctx, execution)
	if err != nil {
		return EnvironmentReloadResult{}, err
	}
	defer plan.endCapture()
	if err := m.applyEnvironmentReload(ctx, execution, plan, restoreSessionID); err != nil {
		return EnvironmentReloadResult{}, err
	}
	return EnvironmentReloadResult{Changes: plan.changes}, nil
}

func (m *Manager) applyEnvironmentReload(ctx context.Context, execution *AgentExecution, plan environmentReloadPlan, restoreSessionID string) error {
	previous := execution.RuntimeEnvironment()
	previousOverlay, _ := execution.metadataValue(runtimeEnvOverlayMetadataKey)
	execution.replaceRuntimeEnvironmentForReload(plan.env, plan.unset)
	if plan.overlay != nil {
		execution.setMetadataValue(runtimeEnvOverlayMetadataKey, plan.overlay)
	}
	stopped := false
	err := m.restartAgentProcess(ctx, execution.ID, nil, agentRestartOptions{
		restoreSessionID: restoreSessionID, stopped: &stopped,
	})
	if err == nil {
		execution.recordRemovedEnvironment(plan.unset, plan.env)
		execution.setAppliedEnvironment(plan.fingerprint, plan.references, plan.readAt, m.envChanges.since(plan.readAt))
		execution.finishContextResetRecovery(true, "")
		m.logger.Info("agent environment reloaded",
			zap.String("execution_id", execution.ID),
			zap.String("session_id", execution.SessionID),
			zap.Bool("conversation_restored", restoreSessionID != ""),
			zap.Int("changed_keys", len(plan.changes)))
		return nil
	}
	if !stopped {
		execution.replaceRuntimeEnvironmentForReload(previous, nil)
		if plan.overlay != nil {
			execution.setMetadataValue(runtimeEnvOverlayMetadataKey, previousOverlay)
		}
		return err
	}
	execution.finishContextResetRecovery(false, ErrEnvironmentReloadRestartFailed.Error())
	if restoreSessionID == "" {
		return fmt.Errorf("%w: %v", ErrEnvironmentReloadRestartFailed, err)
	}
	// Keep the saved conversation so Restart session can still restore it.
	_ = m.executionStore.WithLock(execution.ID, func(current *AgentExecution) {
		if current.ACPSessionID == "" {
			current.ACPSessionID = restoreSessionID
		}
	})
	m.logger.Warn("agent environment reload could not restore the conversation",
		zap.String("execution_id", execution.ID),
		zap.String("session_id", execution.SessionID))
	return fmt.Errorf("%w: %v", ErrEnvironmentReloadRestoreFailed, err)
}

// planEnvironmentReload resolves the current configured environment without
// touching the running agent. Values the launch supplied outside configured
// bindings are kept; configured keys that are no longer bound are removed.
func (m *Manager) planEnvironmentReload(ctx context.Context, execution *AgentExecution) (plan environmentReloadPlan, err error) {
	readAt, endCapture := m.envChanges.begin()
	defer func() {
		if err != nil {
			endCapture()
		}
	}()
	resolved, sources, err := m.resolveExecutionEnvironmentForReload(ctx, execution)
	if err != nil {
		return environmentReloadPlan{}, err
	}
	definitions, err := m.configuredEnvironmentDefinitions(ctx, m.executionEnvironmentScope(execution), sources)
	if err != nil {
		return environmentReloadPlan{}, err
	}
	fingerprint, err := runtimeenv.ComputeFingerprint(definitions)
	if err != nil {
		return environmentReloadPlan{}, err
	}
	plan = environmentReloadPlan{
		env:         execution.RuntimeEnvironment(),
		fingerprint: fingerprint,
		references:  m.appliedSlotReferences(ctx, execution, definitions, fingerprint),
		readAt:      readAt,
		endCapture:  endCapture,
	}
	if plan.env == nil {
		plan.env = make(map[string]string, len(resolved))
	}
	var removed []string
	if applied, valueChanged, known := execution.appliedEnvironmentSnapshot(); known {
		plan.changes = runtimeenv.DiffFingerprints(applied, fingerprint, valueChanged)
		removed = runtimeenv.RemovedKeys(applied, fingerprint)
		for _, key := range removed {
			delete(plan.env, key)
			if _, stillSet := resolved[key]; !stillSet {
				plan.unset = append(plan.unset, key)
			}
		}
	}
	maps.Copy(plan.env, resolved)
	plan.overlay = reloadedRunOverlay(execution.MetadataSnapshot(), resolved, removed)
	if len(plan.unset) > 0 {
		if err := m.requireAgentctlCapability(ctx, execution, agentctltypes.AgentUnsetEnvCapability); err != nil {
			return environmentReloadPlan{}, ErrAgentctlUpgradeRequired
		}
	}
	return plan, nil
}

// reloadedRunOverlay returns the retained SetExecutionEnv overlay with removed
// keys dropped and resolved keys refreshed, so the restart's merge cannot put
// a previous value back. Other per-run values are kept. Nil when the execution
// has no overlay.
func reloadedRunOverlay(metadata map[string]interface{}, resolved map[string]string, removed []string) map[string]string {
	if !hasRuntimeEnvOverlay(metadata) {
		return nil
	}
	overlay := runtimeEnvFromMetadata(metadata)
	for _, key := range removed {
		if _, stillSet := resolved[key]; !stillSet {
			delete(overlay, key)
		}
	}
	for key := range overlay {
		if value, ok := resolved[key]; ok {
			overlay[key] = value
		}
	}
	return overlay
}

// resolveExecutionEnvironmentForReload resolves the execution's environment
// through the same path as a prepared workspace launch, with the preferred
// shell the launch applied overriding profile shell bindings. It
// also returns the binding reads it resolved, so the applied fingerprint
// describes exactly the released values.
func (m *Manager) resolveExecutionEnvironmentForReload(ctx context.Context, execution *AgentExecution) (map[string]string, environmentSources, error) {
	agentConfig, profileInfo, err := m.getAgentConfigAndProfileForExecution(ctx, execution)
	if err != nil {
		return nil, environmentSources{}, err
	}
	executorProfileID := ""
	if m.executorProfileReader != nil {
		executorProfileID = m.terminalExecutorProfileID(ctx, execution.SessionID, execution.TaskEnvironmentID)
	}
	info := &WorkspaceInfo{
		TaskID:            execution.TaskID,
		SessionID:         execution.SessionID,
		TaskEnvironmentID: execution.TaskEnvironmentID,
		WorkspaceID:       execution.WorkspaceID,
		WorkspacePath:     execution.WorkspacePath,
		ExecutorType:      execution.ExecutorType,
		AgentProfileID:    firstNonEmpty(execution.OfficeAgentProfileID, execution.AgentProfileID),
		ExecutorProfileID: executorProfileID,
		Metadata:          execution.MetadataSnapshot(),
		preferredShellEnv: execution.preferredShellEnvironment(),
	}
	executionProfileID := firstNonEmpty(execution.ExecutionProfileID, execution.AgentProfileID)
	preparation, err := m.prepareExecutionEnvironment(ctx, execution.TaskID, info, execution.ID, executionProfileID, agentConfig, profileInfo)
	if err != nil {
		return nil, environmentSources{}, err
	}
	// The restart keeps the launch's auth policy, which decides the provider
	// keys it delivers, so a changed policy would silently drop new values.
	if preparation.agentAuthMode != execution.AgentAuthMode || (preparation.llmProxy == nil) != (execution.LLMProxy == nil) {
		return nil, environmentSources{}, ErrEnvironmentReloadAuthChanged
	}
	env := preparation.env
	if env == nil {
		env = make(map[string]string)
	}
	if err := applyToolTimeoutFloor(env, agentConfig, info.Metadata); err != nil {
		return nil, environmentSources{}, err
	}
	sources := preparation.sources
	if executionProfileID != execution.AgentProfileID {
		// The fingerprint follows the execution profile, which this
		// preparation did not load as the agent profile.
		sources.agentProfile = nil
	}
	return env, sources, nil
}

func (m *Manager) requireAgentctlCapability(ctx context.Context, execution *AgentExecution, capability string) error {
	client, release := execution.AcquireAgentCtlClient()
	defer release()
	if client == nil {
		return fmt.Errorf("execution %q has no agentctl client", execution.ID)
	}
	return client.RequireCapability(ctx, capability)
}
