package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	agentruntime "github.com/kandev/kandev/internal/agent/runtime"
	"github.com/kandev/kandev/internal/orchestrator/dto"
	"github.com/kandev/kandev/internal/orchestrator/messagequeue"
	"github.com/kandev/kandev/internal/task/models"
)

// Statuses returned to an agent that calls the reload tool.
const (
	AgentEnvironmentReloadScheduled = "scheduled"
	AgentEnvironmentReloadCurrent   = "current"
	AgentEnvironmentReloadRefused   = "refused"
)

// ErrEnvironmentReloadSessionNotFound reports a session outside the calling task.
var ErrEnvironmentReloadSessionNotFound = errors.New("session not found for this task")

// AgentEnvironmentReloadReply is the synchronous answer to an agent's reload request.
type AgentEnvironmentReloadReply struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// RequestAgentEnvironmentReload answers an agent's reload request from the
// staleness projection and reload mode. A scheduled reload runs after the
// agent's turn ends and holds turn-complete transitions until then.
func (s *Service) RequestAgentEnvironmentReload(ctx context.Context, taskID, sessionID string) (AgentEnvironmentReloadReply, error) {
	if err := s.authorizeSessionControl(ctx, sessionID); err != nil {
		return AgentEnvironmentReloadReply{}, err
	}
	session, err := s.repo.GetTaskSession(ctx, sessionID)
	if err != nil || session == nil || session.TaskID != taskID {
		return AgentEnvironmentReloadReply{}, ErrEnvironmentReloadSessionNotFound
	}
	if projection := s.sessionEnvironmentProjection(ctx, sessionID); projection != nil &&
		projection.Status == agentruntime.EnvironmentStatusCurrent {
		return AgentEnvironmentReloadReply{
			Status: AgentEnvironmentReloadCurrent,
			Message: "No bound environment change exists for this session, so Kandev will not reload. " +
				"To provide a credential, a user must bind a secret to an attached repository, " +
				"the executor profile, or the agent profile.",
		}, nil
	}
	err = s.RequestEnvironmentReload(ctx, sessionID, EnvironmentReloadOriginAgent, false)
	switch {
	case errors.Is(err, ErrEnvironmentReloadAgentCannotRestore), errors.Is(err, ErrEnvironmentReloadUnavailable):
		return AgentEnvironmentReloadReply{
			Status:  AgentEnvironmentReloadRefused,
			Message: "Kandev will not reload the environment: " + err.Error() + ".",
		}, nil
	case err != nil:
		return AgentEnvironmentReloadReply{}, err
	}
	return AgentEnvironmentReloadReply{
		Status: AgentEnvironmentReloadScheduled,
		Message: "Kandev will reload this session's environment after your current turn ends. " +
			"End your turn now. Kandev will then send you a message naming the changed variables.",
	}, nil
}

// turnCompleteBlockedByEnvironmentReload holds workflow turn-complete
// transitions while an agent-requested reload is pending. Any pending step
// signal stays for the continuation turn's completion.
func (s *Service) turnCompleteBlockedByEnvironmentReload(ctx context.Context, taskID, sessionID string, session *models.TaskSession) bool {
	if !s.envReloads.holdsTurnComplete(sessionID) {
		return false
	}
	s.logger.Info("deferring on_turn_complete while an agent-requested environment reload is pending",
		zap.String("task_id", taskID),
		zap.String("session_id", sessionID))
	s.setSessionWaitingForInput(ctx, taskID, sessionID, session)
	return true
}

// environmentReloadContinuationStates are the session states in which an
// agent continuation is still relevant. A stopped or ended session drops it.
var environmentReloadContinuationStates = []string{
	string(models.TaskSessionStateWaitingForInput),
	string(models.TaskSessionStateRunning),
}

// deliverEnvironmentReloadContinuation queues the Kandev-authored prompt that
// tells the agent its reload outcome, and dispatches it when the session is
// promptable. A failed queue insert keeps the continuation for the next
// settle point; the client queue ID makes the retry idempotent.
func (s *Service) deliverEnvironmentReloadContinuation(ctx context.Context, sessionID string) {
	if s.messageQueue == nil {
		return
	}
	continuation, ok := s.envReloads.claimContinuation(sessionID)
	if !ok {
		return
	}
	session, err := s.repo.GetTaskSession(ctx, sessionID)
	if err != nil {
		s.logger.Warn("environment reload continuation: read session, will retry", zap.String("session_id", sessionID), zap.Error(err))
		s.envReloads.releaseContinuation(sessionID, continuation.clientQueueID)
		return
	}
	if session == nil {
		s.envReloads.finishContinuation(sessionID, continuation.clientQueueID)
		return
	}
	identity, err := s.messageQueue.ResolveSessionIdentity(ctx, session.TaskID, sessionID)
	if err == nil {
		_, _, err = s.messageQueue.QueueMessageWithMetadataForSessionWithClientQueueIDInStates(
			ctx, identity, continuation.clientQueueID, environmentReloadContinuationPrompt(continuation.result), "",
			messagequeue.QueuedByServer, false, nil, nil, nil, environmentReloadContinuationStates,
		)
	}
	switch {
	case errors.Is(err, messagequeue.ErrSessionStateNotAdmissible):
		s.logger.Info("environment reload continuation dropped: session is no longer active", zap.String("session_id", sessionID))
		s.envReloads.finishContinuation(sessionID, continuation.clientQueueID)
		return
	case err != nil:
		s.logger.Warn("environment reload continuation: queue prompt, will retry", zap.String("session_id", sessionID), zap.Error(err))
		s.envReloads.releaseContinuation(sessionID, continuation.clientQueueID)
		return
	}
	s.envReloads.finishContinuation(sessionID, continuation.clientQueueID)
	s.publishQueueStatusEventForIdentity(ctx, identity)
	if _, err := s.drainQueuedMessageForPromptableSessionForIdentity(ctx, identity); err != nil {
		s.logger.Warn("environment reload continuation: dispatch prompt", zap.String("session_id", sessionID), zap.Error(err))
	}
}

func environmentReloadContinuationPrompt(result *dto.SessionEnvironmentReloadResult) string {
	if result.Status != environmentReloadSucceeded {
		if environmentReloadFailedAfterStop(result.Code) {
			return fmt.Sprintf("Kandev stopped the agent to reload this session's environment, but the reload did not finish: %s. "+
				"Check which environment values are present before relying on them. Continue your work.", result.Error)
		}
		return fmt.Sprintf("Kandev could not reload this session's environment: %s. "+
			"You are still running with the previous environment. Continue your work.", result.Error)
	}
	if len(result.Changes) == 0 {
		return "Kandev reloaded this session's environment. No environment variable changed. Continue your work."
	}
	changes := make([]string, 0, len(result.Changes))
	for _, change := range result.Changes {
		changes = append(changes, fmt.Sprintf("%s (%s)", change.Key, change.Kind))
	}
	return "Kandev reloaded this session's environment and restored this conversation. Changed variables: " +
		strings.Join(changes, ", ") + ". Continue your work."
}
