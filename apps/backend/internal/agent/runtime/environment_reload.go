package runtime

import "github.com/kandev/kandev/internal/agent/runtime/lifecycle"

// Session environment reload contract re-exported for orchestrator callers.
type (
	EnvironmentStatus       = lifecycle.EnvironmentStatus
	EnvironmentReloadMode   = lifecycle.EnvironmentReloadMode
	EnvironmentReloadResult = lifecycle.EnvironmentReloadResult
)

const (
	EnvironmentStatusCurrent         = lifecycle.EnvironmentStatusCurrent
	EnvironmentReloadRestore         = lifecycle.EnvironmentReloadRestore
	EnvironmentReloadNewConversation = lifecycle.EnvironmentReloadNewConversation
)

var (
	ErrAgentctlUpgradeRequired        = lifecycle.ErrAgentctlUpgradeRequired
	ErrEnvironmentReloadRestoreFailed = lifecycle.ErrEnvironmentReloadRestoreFailed
	ErrEnvironmentReloadRestartFailed = lifecycle.ErrEnvironmentReloadRestartFailed
	ErrEnvironmentReloadAuthChanged   = lifecycle.ErrEnvironmentReloadAuthChanged
	ErrEnvironmentReloadUnavailable   = lifecycle.ErrEnvironmentReloadUnavailable
	ErrProfileSecretUnavailable       = lifecycle.ErrProfileSecretUnavailable
)
