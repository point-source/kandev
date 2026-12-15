package lifecycle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// A workspace-only execution promoted to an agent adopts the launch's
// environment, so its applied environment is known from then on.
func TestWorkspacePromotionCapturesAppliedEnvironment(t *testing.T) {
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(helper.Close)
	_, execution := workspaceSourceTestManager(t, helper.URL, nil)
	mgr := newTestManager(t)
	require.NoError(t, mgr.executionStore.Add(execution))
	execution.TaskID, execution.WorkspaceID = "task-a", "workspace"
	mgr.profileResolver = &countingProfileResolver{info: &AgentProfileInfo{ProfileID: "profile", AgentName: "auggie"}}

	status, ok := mgr.EnvironmentStatus(context.Background(), execution.SessionID)
	require.True(t, ok)
	require.Equal(t, EnvironmentStatusUnknown, status.Status)

	req := &LaunchRequest{
		TaskID: execution.TaskID, SessionID: execution.SessionID, WorkspaceID: execution.WorkspaceID,
		AgentProfileID: "profile", IsPassthrough: true,
	}
	require.NoError(t, mgr.promoteWorkspaceExecution(context.Background(), execution, req))

	status, ok = mgr.EnvironmentStatus(context.Background(), execution.SessionID)
	require.True(t, ok)
	require.Equal(t, EnvironmentStatusCurrent, status.Status)
}
