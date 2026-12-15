package handlers

import (
	"context"
	"encoding/json"
	"errors"

	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/orchestrator"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// EnvironmentReloadRequester answers an agent's request to reload its own
// session environment.
type EnvironmentReloadRequester interface {
	RequestAgentEnvironmentReload(ctx context.Context, taskID, sessionID string) (orchestrator.AgentEnvironmentReloadReply, error)
}

// SetEnvironmentReloadRequester wires reload_environment_kandev.
func (h *Handlers) SetEnvironmentReloadRequester(requester EnvironmentReloadRequester) {
	h.environmentReloader = requester
}

func (h *Handlers) handleReloadEnvironment(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		TaskID    string `json:"task_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" || req.SessionID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id and session_id are required", nil)
	}
	if h.environmentReloader == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeUnavailable, "Environment reload is not available", nil)
	}
	reply, err := h.environmentReloader.RequestAgentEnvironmentReload(ctx, req.TaskID, req.SessionID)
	if errors.Is(err, orchestrator.ErrEnvironmentReloadSessionNotFound) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, err.Error(), nil)
	}
	if err != nil {
		h.logger.Warn("environment reload request failed",
			zap.String("task_id", req.TaskID), zap.String("session_id", req.SessionID), zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "Environment reload is not allowed for this session", nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, reply)
}
