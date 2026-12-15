package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kandev/kandev/internal/task/models"
)

// A reload failure can carry helper or secret error text that echoes a
// submitted value; the log keeps only the sanitized code.
func TestEnvironmentReloadFailureLogOmitsTheRawError(t *testing.T) {
	svc, _, agents := newEnvironmentReloadTestService(t, models.TaskSessionStateWaitingForInput)
	log, observed := observingTestLogger(t)
	svc.logger = log
	agents.err = errors.New("configure rejected NPM_TOKEN=sentinel-value-7c1 for secret sec-9f2")

	if err := svc.RequestEnvironmentReload(context.Background(), "session1", EnvironmentReloadOriginUser, false); err != nil {
		t.Fatalf("RequestEnvironmentReload: %v", err)
	}
	svc.envReloads.wait()

	logged := false
	for _, entry := range observed.All() {
		if entry.Message == "environment reload failed" {
			logged = true
		}
		text := entry.Message
		for _, field := range entry.Context {
			text += " " + field.String
			if field.Interface != nil {
				if err, ok := field.Interface.(error); ok {
					text += " " + err.Error()
				}
			}
		}
		if strings.Contains(text, "sentinel-value-7c1") || strings.Contains(text, "sec-9f2") {
			t.Fatalf("log entry %q exposes the raw error: %s", entry.Message, text)
		}
	}
	if !logged {
		t.Fatal("the reload failure was not logged")
	}
}
