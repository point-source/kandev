package main

import (
	"context"
	"strings"
	"testing"
)

type environmentReloadFakeAgent struct {
	result string
	tool   string
	texts  []string
}

func (f *environmentReloadFakeAgent) text(message string) { f.texts = append(f.texts, message) }

func (f *environmentReloadFakeAgent) callMCPToolCtx(_ context.Context, _, tool string, _ map[string]any) (string, error) {
	f.tool = tool
	return f.result, nil
}

func TestRequestEnvironmentReloadReportsToolStatus(t *testing.T) {
	agent := &environmentReloadFakeAgent{result: `{"status":"scheduled","message":"after your current turn"}`}
	requestEnvironmentReload(agent)
	if agent.tool != "reload_environment_kandev" || len(agent.texts) != 1 || agent.texts[0] != "env-reload scheduled" {
		t.Fatalf("tool=%q texts=%v", agent.tool, agent.texts)
	}
}

func TestEnvironmentProbeTextNeverShowsValue(t *testing.T) {
	if got := environmentProbeText("", false); !strings.HasSuffix(got, "missing") {
		t.Fatalf("missing probe = %q", got)
	}
	got := environmentProbeText("first-value", true)
	if strings.Contains(got, "first-value") || got == environmentProbeText("second-value", true) {
		t.Fatalf("probe = %q", got)
	}
}
