package mcp

import (
	"context"
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	ws "github.com/kandev/kandev/pkg/websocket"
)

const reloadEnvironmentToolName = "reload_environment_kandev"

// registerReloadEnvironmentTool lets a task agent ask Kandev to apply changed
// secrets and environment settings to its own session after the current turn.
func (s *Server) registerReloadEnvironmentTool() {
	s.mcpServer.AddTool(
		mcp.NewTool(reloadEnvironmentToolName,
			mcp.WithDescription(`Ask Kandev to reload this session's environment variables after changed secrets or profile settings. The reload runs after your current turn ends; it restarts the agent process and restores this conversation, keeping the worktree and branch. When the result says a reload is scheduled, end your turn. Kandev then sends you a message listing the changed variable names, or the reason the reload failed. Returns without scheduling when nothing changed or this agent cannot restore its conversation.`),
		),
		s.wrapHandler(reloadEnvironmentToolName, s.reloadEnvironmentHandler()),
	)
}

func (s *Server) reloadEnvironmentHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if s.taskID == "" || s.sessionID == "" {
			return mcp.NewToolResultError(reloadEnvironmentToolName + " requires a bound task and session"), nil
		}
		payload := map[string]interface{}{
			mcpKeyTaskID: s.taskID,
			"session_id": s.sessionID,
		}
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPReloadEnvironment, payload, &result); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		data, _ := json.MarshalIndent(result, "", "  ")
		return mcp.NewToolResultText(string(data)), nil
	}
}
