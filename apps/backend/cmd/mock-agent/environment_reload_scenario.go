package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
)

// environmentReloadProbeKey is the variable E2E binds to a workspace secret.
// The scenario reports a short digest so tests never render the value.
const environmentReloadProbeKey = "E2E_RELOAD_TOKEN"

type environmentReloadAgent interface {
	text(string)
	callMCPToolCtx(ctx context.Context, serverName, toolName string, args map[string]any) (string, error)
}

func scenarioEnvironmentProbe(e *emitter) {
	e.text(environmentProbeText(os.LookupEnv(environmentReloadProbeKey)))
}

func scenarioEnvironmentReloadRequest(e *emitter) {
	requestEnvironmentReload(e)
}

func environmentProbeText(value string, present bool) string {
	if !present {
		return "env-probe " + environmentReloadProbeKey + " missing"
	}
	sum := sha256.Sum256([]byte(value))
	return "env-probe " + environmentReloadProbeKey + " sha256:" + hex.EncodeToString(sum[:])[:12]
}

// requestEnvironmentReload calls the reload tool and reports its status, then
// ends the turn as the tool description instructs.
func requestEnvironmentReload(agent environmentReloadAgent) {
	result, err := agent.callMCPToolCtx(context.Background(), "kandev", "reload_environment_kandev", map[string]any{})
	if err != nil {
		agent.text("env-reload request failed: " + err.Error())
		return
	}
	var reply struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(result), &reply); err != nil || reply.Status == "" {
		agent.text("env-reload request returned an unreadable result")
		return
	}
	agent.text("env-reload " + reply.Status)
}
