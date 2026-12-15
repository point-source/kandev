// Package dto provides Data Transfer Objects for the orchestrator module.
package dto

import "github.com/kandev/kandev/internal/agentruntime"

// GetStatusRequest is the request for orchestrator.status
type GetStatusRequest struct{}

// StatusResponse is the response for orchestrator.status
type StatusResponse struct {
	Running      bool `json:"running"`
	ActiveAgents int  `json:"active_agents"`
	QueuedTasks  int  `json:"queued_tasks"`
}

// GetQueueRequest is the request for orchestrator.queue
type GetQueueRequest struct{}

// QueuedTaskDTO represents a task in the queue
type QueuedTaskDTO struct {
	TaskID   string `json:"task_id"`
	Priority int    `json:"priority"`
	QueuedAt string `json:"queued_at"`
}

// QueueResponse is the response for orchestrator.queue
type QueueResponse struct {
	Tasks []QueuedTaskDTO `json:"tasks"`
	Total int             `json:"total"`
}

// TaskSessionCapabilities describes the launch features supported by the
// current session executor. It is backend-owned so clients never infer runtime
// support from an executor name or browser platform.
type TaskSessionCapabilities struct {
	EmbeddedVscode bool `json:"embedded_vscode"`
}

// SessionEnvironmentChange names one environment key whose configured source
// differs from the running agent's environment. It never carries a value.
type SessionEnvironmentChange struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
}

// SessionEnvironment is the browser projection of a live session's
// environment status.
type SessionEnvironment struct {
	Status  string                     `json:"status"`
	Changes []SessionEnvironmentChange `json:"changes,omitempty"`
	Error   string                     `json:"error,omitempty"`
	// Key names the conflicting key of an invalid environment.
	Key    string                    `json:"key,omitempty"`
	Reload *SessionEnvironmentReload `json:"reload,omitempty"`
}

// SessionEnvironmentReload reports how the session can reload and the state
// of its reload request. Mode is restore, new_conversation, or unavailable.
type SessionEnvironmentReload struct {
	Mode          string                          `json:"mode"`
	Pending       bool                            `json:"pending"`
	Running       bool                            `json:"running"`
	PendingOrigin string                          `json:"pending_origin,omitempty"`
	LastResult    *SessionEnvironmentReloadResult `json:"last_result,omitempty"`
}

// SessionEnvironmentReloadResult is the outcome of the last reload. Code is
// stable for clients; Error is a sanitized message.
type SessionEnvironmentReloadResult struct {
	// ID identifies one finished attempt, so clients can tell repeated
	// identical outcomes apart.
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
	Mode   string `json:"mode,omitempty"`
	Code   string `json:"code,omitempty"`
	Error  string `json:"error,omitempty"`
	// Key names the environment key a conflict or secret failure is about.
	Key     string                     `json:"key,omitempty"`
	Changes []SessionEnvironmentChange `json:"changes,omitempty"`
}

// TaskSessionStatusResponse is the response for task.session.status
type TaskSessionStatusResponse struct {
	// Session metadata
	SessionID      string `json:"session_id"`
	TaskID         string `json:"task_id"`
	State          string `json:"state"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	AgentProfileID string `json:"agent_profile_id,omitempty"`

	// Runtime status
	IsAgentRunning  bool `json:"is_agent_running"`  // Agent process is currently running
	IsResumable     bool `json:"is_resumable"`      // Session can be resumed
	NeedsResume     bool `json:"needs_resume"`      // Session needs resumption (page reload scenario)
	IsIdleSuspended bool `json:"is_idle_suspended"` // Workspace policy parked this session
	// Environment compares the live agent's applied bindings with current
	// configuration. Nil when no agent execution is live.
	Environment             *SessionEnvironment `json:"environment,omitempty"`
	AutoResumeAllowed       bool                `json:"auto_resume_allowed"` // Passive inspection may resume this session
	AutoResumeBlockedReason string              `json:"auto_resume_blocked_reason,omitempty"`
	NeedsWorkspaceRestore   bool                `json:"needs_workspace_restore"` // Session workspace can be restored (terminal state)
	ResumeReason            string              `json:"resume_reason,omitempty"` // Why resume is needed (e.g., "agent_not_running")

	// ACP session info
	ACPSessionID string `json:"acp_session_id,omitempty"`

	// Executor/runtime info
	ExecutorID       string                  `json:"executor_id,omitempty"`
	ExecutorType     string                  `json:"executor_type,omitempty"`
	ExecutorName     string                  `json:"executor_name,omitempty"`
	Runtime          agentruntime.Runtime    `json:"runtime,omitempty"`
	IsRemoteExecutor bool                    `json:"is_remote_executor"`
	Capabilities     TaskSessionCapabilities `json:"capabilities"`
	RemoteState      string                  `json:"remote_state,omitempty"`
	RemoteName       string                  `json:"remote_name,omitempty"`
	RemoteCreatedAt  string                  `json:"remote_created_at,omitempty"`
	RemoteCheckedAt  string                  `json:"remote_checked_at,omitempty"`
	RemoteStatusErr  string                  `json:"remote_status_error,omitempty"`

	// Worktree info
	WorktreePath   *string `json:"worktree_path,omitempty"`
	WorktreeBranch *string `json:"worktree_branch,omitempty"`

	// Error info
	Error string `json:"error,omitempty"`
}

// SuccessResponse is a generic success response
type SuccessResponse struct {
	Success bool `json:"success"`
}

// PermissionRespondResponse is the response for permission.respond
type PermissionRespondResponse struct {
	Success   bool   `json:"success"`
	SessionID string `json:"session_id"`
	PendingID string `json:"pending_id"`
}

// CancelAgentRequest is the payload for the agent.cancel WebSocket action.
type CancelAgentRequest struct {
	SessionID string `json:"session_id"`
}

// CancelAgentResponse is the response for the agent.cancel WebSocket action.
type CancelAgentResponse struct {
	Success   bool   `json:"success"`
	SessionID string `json:"session_id"`
}
