package mcp

import (
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	ws "github.com/kandev/kandev/pkg/websocket"
)

func TestReloadEnvironmentToolRegistersOnlyForKanbanTasks(t *testing.T) {
	task := New(&testBackend{}, "session-1", "task-1", 10005, newTestLogger(t), "", false, ModeTask)
	tool, ok := task.mcpServer.ListTools()["reload_environment_kandev"]
	require.True(t, ok)
	assert.Contains(t, tool.Tool.Description, "after")
	assert.Contains(t, tool.Tool.Description, "end your turn")
	assert.Equal(t, mcpprofile.PackageCore, builtinToolPackage("reload_environment_kandev"))

	for _, mode := range []string{ModeConfig, ModeOffice, ModeExternal} {
		t.Run(mode, func(t *testing.T) {
			s := New(&testBackend{}, "session-1", "task-1", 10005, newTestLogger(t), "", false, mode)
			assert.NotContains(t, s.mcpServer.ListTools(), "reload_environment_kandev")
		})
	}
}

func TestReloadEnvironmentToolForwardsBoundSession(t *testing.T) {
	backend := &testBackend{response: map[string]interface{}{
		"status":  "scheduled",
		"message": "Kandev will reload the environment after this turn ends.",
	}}
	s := New(backend, "session-1", "task-1", 10005, newTestLogger(t), "", false, ModeTask)

	result := callTool(t, s, "reload_environment_kandev", map[string]interface{}{})

	require.False(t, result.IsError)
	assert.Equal(t, ws.ActionMCPReloadEnvironment, backend.lastAction)
	assert.Equal(t, map[string]interface{}{"task_id": "task-1", "session_id": "session-1"}, backend.lastPayload)
	text, ok := result.Content[0].(mcplib.TextContent)
	require.True(t, ok)
	assert.Contains(t, text.Text, "after this turn ends")
}

func TestReloadEnvironmentToolRequiresBoundSession(t *testing.T) {
	backend := &testBackend{}
	s := New(backend, "", "task-1", 10005, newTestLogger(t), "", false, ModeTask)

	result := callTool(t, s, "reload_environment_kandev", map[string]interface{}{})

	require.True(t, result.IsError)
	assert.Empty(t, backend.lastAction)
}
