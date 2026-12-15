package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/orchestrator"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type fakeEnvironmentReloadRequester struct {
	taskID, sessionID string
	reply             orchestrator.AgentEnvironmentReloadReply
	err               error
}

func (f *fakeEnvironmentReloadRequester) RequestAgentEnvironmentReload(_ context.Context, taskID, sessionID string) (orchestrator.AgentEnvironmentReloadReply, error) {
	f.taskID, f.sessionID = taskID, sessionID
	return f.reply, f.err
}

func reloadCallerContext() context.Context {
	return mcpscope.WithPrincipal(context.Background(), mcpscope.Principal{
		CallerTaskID: "task-1", CallerSessionID: "session-1",
	})
}

func TestHandleReloadEnvironmentReturnsReply(t *testing.T) {
	requester := &fakeEnvironmentReloadRequester{reply: orchestrator.AgentEnvironmentReloadReply{
		Status: orchestrator.AgentEnvironmentReloadScheduled, Message: "after your current turn",
	}}
	h := &Handlers{logger: testLogger(t).WithFields()}
	h.SetEnvironmentReloadRequester(requester)

	resp, err := h.handleReloadEnvironment(reloadCallerContext(), makeWSMessage(t, ws.ActionMCPReloadEnvironment, map[string]interface{}{
		"task_id": "task-1", "session_id": "session-1",
	}))

	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(resp.Payload, &payload))
	assert.Equal(t, map[string]string{"status": "scheduled", "message": "after your current turn"}, payload)
	assert.Equal(t, "task-1", requester.taskID)
	assert.Equal(t, "session-1", requester.sessionID)
}

func TestHandleReloadEnvironmentRejectsInvalidRequests(t *testing.T) {
	h := &Handlers{logger: testLogger(t).WithFields()}
	resp, err := h.handleReloadEnvironment(reloadCallerContext(), makeWSMessage(t, ws.ActionMCPReloadEnvironment, map[string]interface{}{
		"task_id": "task-1",
	}))
	require.NoError(t, err)
	assert.Equal(t, ws.MessageTypeError, resp.Type)

	h.SetEnvironmentReloadRequester(&fakeEnvironmentReloadRequester{err: orchestrator.ErrEnvironmentReloadSessionNotFound})
	resp, err = h.handleReloadEnvironment(reloadCallerContext(), makeWSMessage(t, ws.ActionMCPReloadEnvironment, map[string]interface{}{
		"task_id": "task-1", "session_id": "session-other",
	}))
	require.NoError(t, err)
	assert.Equal(t, ws.MessageTypeError, resp.Type)

	h.SetEnvironmentReloadRequester(&fakeEnvironmentReloadRequester{err: errors.New("secret sk-123 leaked")})
	resp, err = h.handleReloadEnvironment(reloadCallerContext(), makeWSMessage(t, ws.ActionMCPReloadEnvironment, map[string]interface{}{
		"task_id": "task-1", "session_id": "session-1",
	}))
	require.NoError(t, err)
	assert.Equal(t, ws.MessageTypeError, resp.Type)
	assert.NotContains(t, string(resp.Payload), "sk-123")
}

func TestHandleReloadEnvironmentTargetsOnlyTheCallingSession(t *testing.T) {
	cases := map[string]struct {
		ctx     context.Context
		payload map[string]interface{}
	}{
		"missing caller identity": {context.Background(), map[string]interface{}{"task_id": "task-1", "session_id": "session-1"}},
		"sibling session":         {reloadCallerContext(), map[string]interface{}{"task_id": "task-1", "session_id": "session-2"}},
		"another task":            {reloadCallerContext(), map[string]interface{}{"task_id": "task-2", "session_id": "session-1"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			requester := &fakeEnvironmentReloadRequester{}
			h := &Handlers{logger: testLogger(t).WithFields()}
			h.SetEnvironmentReloadRequester(requester)

			resp, err := h.handleReloadEnvironment(tc.ctx, makeWSMessage(t, ws.ActionMCPReloadEnvironment, tc.payload))

			require.NoError(t, err)
			assert.Equal(t, ws.MessageTypeError, resp.Type)
			assert.Empty(t, requester.sessionID, "the request reached the coordinator")
		})
	}
}
