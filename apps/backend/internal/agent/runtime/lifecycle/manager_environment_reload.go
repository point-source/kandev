package lifecycle

import (
	"context"
	"errors"
	"fmt"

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
)

// EnvironmentReloadResult lists the configured keys the reload changed.
type EnvironmentReloadResult struct {
	Changes []runtimeenv.Change
}

// EnvironmentReloadModeForSession reports how a live session can reload.
func (m *Manager) EnvironmentReloadModeForSession(ctx context.Context, sessionID string) EnvironmentReloadMode {
	execution, ok := m.executionStore.GetBySessionID(sessionID)
	if !ok || execution == nil || execution.TaskID == "" || execution.PassthroughProcessID != "" {
		return EnvironmentReloadUnavailable
	}
	agentConfig, _, err := m.getAgentConfigAndProfileForExecution(ctx, execution)
	if err != nil || agentConfig == nil || agentConfig.Runtime() == nil {
		return EnvironmentReloadUnavailable
	}
	session := agentConfig.Runtime().SessionConfig
	if session.NativeSessionResume && session.SupportsRecovery() && execution.ACPSessionID != "" {
		return EnvironmentReloadRestore
	}
	return EnvironmentReloadNewConversation
}

// environmentReloadPlan is the preflighted replacement environment.
type environmentReloadPlan struct {
	env         map[string]string
	unset       []string
	fingerprint runtimeenv.Fingerprint
	references  map[string][]string
	changes     []runtimeenv.Change
}

// ReloadAgentEnvironment restarts only the agent process of the session's live
// execution with the current configured environment. The agentctl instance,
// workspace, and workspace processes stay running. In restore mode the agent
// resumes the same conversation; otherwise it starts a new one.
func (m *Manager) ReloadAgentEnvironment(ctx context.Context, sessionID string, mode EnvironmentReloadMode) (EnvironmentReloadResult, error) {
	execution, ok := m.executionStore.GetBySessionID(sessionID)
	if !ok || execution == nil || execution.TaskID == "" || execution.PassthroughProcessID != "" {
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
	if err := m.applyEnvironmentReload(ctx, execution, plan, restoreSessionID); err != nil {
		return EnvironmentReloadResult{}, err
	}
	return EnvironmentReloadResult{Changes: plan.changes}, nil
}

func (m *Manager) applyEnvironmentReload(ctx context.Context, execution *AgentExecution, plan environmentReloadPlan, restoreSessionID string) error {
	previous := execution.RuntimeEnvironment()
	execution.replaceRuntimeEnvironmentForReload(plan.env, plan.unset)
	stopped := false
	err := m.restartAgentProcess(ctx, execution.ID, nil, agentRestartOptions{
		restoreSessionID: restoreSessionID, stopped: &stopped,
	})
	if err == nil {
		execution.setAppliedEnvironment(plan.fingerprint, plan.references)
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
		return err
	}
	execution.finishContextResetRecovery(false, err.Error())
	if restoreSessionID == "" {
		return err
	}
	// Keep the saved conversation so Restart session can still restore it.
	_ = m.executionStore.WithLock(execution.ID, func(current *AgentExecution) {
		if current.ACPSessionID == "" {
			current.ACPSessionID = restoreSessionID
		}
	})
	m.logger.Warn("agent environment reload could not restore the conversation",
		zap.String("execution_id", execution.ID),
		zap.String("session_id", execution.SessionID),
		zap.Error(err))
	return fmt.Errorf("%w: %v", ErrEnvironmentReloadRestoreFailed, err)
}

// planEnvironmentReload resolves the current configured environment without
// touching the running agent. Values the launch supplied outside configured
// bindings are kept; configured keys that are no longer bound are removed.
func (m *Manager) planEnvironmentReload(ctx context.Context, execution *AgentExecution) (environmentReloadPlan, error) {
	definitions, err := m.configuredEnvironmentDefinitions(ctx, executionEnvironmentScope(execution))
	if err != nil {
		return environmentReloadPlan{}, err
	}
	fingerprint, err := runtimeenv.ComputeFingerprint(definitions)
	if err != nil {
		return environmentReloadPlan{}, err
	}
	resolved, err := m.resolveExecutionEnvironmentForReload(ctx, execution)
	if err != nil {
		return environmentReloadPlan{}, err
	}
	plan := environmentReloadPlan{
		env:         execution.RuntimeEnvironment(),
		fingerprint: fingerprint,
		references:  m.appliedSlotReferences(ctx, execution, definitions, fingerprint),
	}
	if plan.env == nil {
		plan.env = make(map[string]string, len(resolved))
	}
	if applied, valueChanged, known := execution.appliedEnvironmentSnapshot(); known {
		plan.changes = runtimeenv.DiffFingerprints(applied, fingerprint, valueChanged)
		for _, key := range runtimeenv.RemovedKeys(applied, fingerprint) {
			delete(plan.env, key)
			if _, stillSet := resolved[key]; !stillSet {
				plan.unset = append(plan.unset, key)
			}
		}
	}
	for key, value := range resolved {
		plan.env[key] = value
	}
	if len(plan.unset) > 0 {
		if err := m.requireAgentctlCapability(ctx, execution, agentctltypes.AgentUnsetEnvCapability); err != nil {
			return environmentReloadPlan{}, ErrAgentctlUpgradeRequired
		}
	}
	return plan, nil
}

// resolveExecutionEnvironmentForReload resolves the execution's environment
// through the same path as a prepared workspace launch.
func (m *Manager) resolveExecutionEnvironmentForReload(ctx context.Context, execution *AgentExecution) (map[string]string, error) {
	agentConfig, profileInfo, err := m.getAgentConfigAndProfileForExecution(ctx, execution)
	if err != nil {
		return nil, err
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
	}
	executionProfileID := firstNonEmpty(execution.ExecutionProfileID, execution.AgentProfileID)
	preparation, err := m.prepareExecutionEnvironment(ctx, execution.TaskID, info, execution.ID, executionProfileID, agentConfig, profileInfo)
	if err != nil {
		return nil, err
	}
	return preparation.env, nil
}

func (m *Manager) requireAgentctlCapability(ctx context.Context, execution *AgentExecution, capability string) error {
	client, release := execution.AcquireAgentCtlClient()
	defer release()
	if client == nil {
		return fmt.Errorf("execution %q has no agentctl client", execution.ID)
	}
	return client.RequireCapability(ctx, capability)
}
