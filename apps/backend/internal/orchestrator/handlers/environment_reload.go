package handlers

import (
	"context"
	"errors"

	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/orchestrator"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type wsReloadEnvironmentRequest struct {
	SessionID             string `json:"session_id"`
	AcceptNewConversation bool   `json:"accept_new_conversation"`
}

// wsReloadEnvironment queues a reload of the session's agent with the current
// configured environment. It answers once the request is queued.
func (h *Handlers) wsReloadEnvironment(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req wsReloadEnvironmentRequest
	if err := msg.ParsePayload(&req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.SessionID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "session_id is required", nil)
	}
	err := h.service.RequestEnvironmentReload(ctx, req.SessionID, orchestrator.EnvironmentReloadOriginUser, req.AcceptNewConversation)
	switch {
	case err == nil:
		return ws.NewResponse(msg.ID, msg.Action, map[string]any{"queued": true, "session_id": req.SessionID})
	case errors.Is(err, orchestrator.ErrEnvironmentReloadConfirmationRequired):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, err.Error(), map[string]interface{}{"reason": "confirmation_required"})
	case errors.Is(err, orchestrator.ErrEnvironmentReloadUnavailable):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeUnavailable, err.Error(), map[string]interface{}{"reason": "unavailable"})
	default:
		h.logger.Warn("failed to request environment reload", zap.String("session_id", req.SessionID), zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "Environment reload is not allowed for this session", nil)
	}
}
