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
	if !s.envReloads.hasPendingFromAgent(sessionID) {
		return false
	}
	s.logger.Info("deferring on_turn_complete while an agent-requested environment reload is pending",
		zap.String("task_id", taskID),
		zap.String("session_id", sessionID))
	s.setSessionWaitingForInput(ctx, taskID, sessionID, session)
	return true
}

// deliverEnvironmentReloadContinuation queues one Kandev-authored prompt
// that tells the agent the reload outcome, and dispatches it when the
// session is promptable.
func (s *Service) deliverEnvironmentReloadContinuation(ctx context.Context, sessionID string, result *dto.SessionEnvironmentReloadResult) {
	if s.messageQueue == nil {
		return
	}
	session, err := s.repo.GetTaskSession(ctx, sessionID)
	if err != nil || session == nil {
		s.logger.Warn("environment reload continuation: session not found", zap.String("session_id", sessionID), zap.Error(err))
		return
	}
	identity, err := s.messageQueue.ResolveSessionIdentity(ctx, session.TaskID, sessionID)
	if err != nil {
		s.logger.Warn("environment reload continuation: resolve queue identity", zap.String("session_id", sessionID), zap.Error(err))
		return
	}
	if _, err := s.messageQueue.QueueMessageWithMetadataForSession(
		ctx, identity, environmentReloadContinuationPrompt(result), "", messagequeue.QueuedByServer, false, nil, nil,
	); err != nil {
		s.logger.Warn("environment reload continuation: queue prompt", zap.String("session_id", sessionID), zap.Error(err))
		return
	}
	s.publishQueueStatusEventForIdentity(ctx, identity)
	if _, err := s.drainQueuedMessageForPromptableSessionForIdentity(ctx, identity); err != nil {
		s.logger.Warn("environment reload continuation: dispatch prompt", zap.String("session_id", sessionID), zap.Error(err))
	}
}

func environmentReloadContinuationPrompt(result *dto.SessionEnvironmentReloadResult) string {
	if result.Status != environmentReloadSucceeded {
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
