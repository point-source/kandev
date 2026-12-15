package lifecycle

import (
	"context"
	"strings"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
	"github.com/kandev/kandev/internal/task/models"
)

const (
	shellEnvKey        = "SHELL"
	shellCommandEnvKey = "AGENTCTL_SHELL_COMMAND"
)

// PreferredShellProvider reads the user's preferred terminal shell.
type PreferredShellProvider interface {
	PreferredShell(ctx context.Context) (string, error)
}

// IsPreferredShellEnvKey reports whether key is set by the preferred shell.
func IsPreferredShellEnvKey(key string) bool {
	return key == shellEnvKey || key == shellCommandEnvKey
}

// PreferredShellEnv returns the environment values for the user's preferred
// shell, or nil when the provider is absent, fails, or has no preference.
func PreferredShellEnv(ctx context.Context, provider PreferredShellProvider) map[string]string {
	if provider == nil {
		return nil
	}
	preferred, err := provider.PreferredShell(ctx)
	if err != nil {
		return nil
	}
	preferred = strings.TrimSpace(preferred)
	if preferred == "" {
		return nil
	}
	return map[string]string{shellCommandEnvKey: preferred, shellEnvKey: preferred}
}

// launchPreferredShellEnvironment returns the preferred-shell values a launch
// request carries. Only the user's preferred shell sets AGENTCTL_SHELL_COMMAND
// in the managed launch environment; profile bindings arrive as definitions.
func launchPreferredShellEnvironment(env map[string]string) map[string]string {
	command := env[shellCommandEnvKey]
	if command == "" {
		return nil
	}
	return map[string]string{shellCommandEnvKey: command, shellEnvKey: env[shellEnvKey]}
}

// withoutPreferredShellProfileDefinitions drops profile shell bindings, which
// cannot take effect while the preferred shell applies.
func withoutPreferredShellProfileDefinitions(definitions []runtimeenv.Definition) []runtimeenv.Definition {
	filtered := make([]runtimeenv.Definition, 0, len(definitions))
	for _, definition := range definitions {
		profileOrigin := definition.Origin == runtimeenv.OriginAgentProfile || definition.Origin == runtimeenv.OriginExecutorProfile
		if profileOrigin && IsPreferredShellEnvKey(definition.Key) {
			continue
		}
		filtered = append(filtered, definition)
	}
	return filtered
}

// WithoutPreferredShellProfileEnvVars drops profile shell variables before
// resolution, as a launch does, so an unavailable secret behind one cannot
// fail an environment whose shell the preference sets.
func WithoutPreferredShellProfileEnvVars(values []models.ProfileEnvVar) []models.ProfileEnvVar {
	filtered := make([]models.ProfileEnvVar, 0, len(values))
	for _, value := range values {
		if !IsPreferredShellEnvKey(value.Key) {
			filtered = append(filtered, value)
		}
	}
	return filtered
}
