package runtime

import (
	"context"

	"github.com/kandev/kandev/internal/agent/runtime/lifecycle"
	"github.com/kandev/kandev/internal/task/models"
)

// PreferredShellProvider reads the user's preferred shell for launches.
type PreferredShellProvider = lifecycle.PreferredShellProvider

// PreferredShellEnv returns the managed shell variables for the user's preferred shell.
func PreferredShellEnv(ctx context.Context, provider PreferredShellProvider) map[string]string {
	return lifecycle.PreferredShellEnv(ctx, provider)
}

// WithoutPreferredShellProfileEnvVars drops profile bindings that the preferred shell owns.
func WithoutPreferredShellProfileEnvVars(values []models.ProfileEnvVar) []models.ProfileEnvVar {
	return lifecycle.WithoutPreferredShellProfileEnvVars(values)
}
