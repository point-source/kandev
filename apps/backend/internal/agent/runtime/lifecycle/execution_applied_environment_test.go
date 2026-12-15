package lifecycle

import (
	"slices"
	"testing"

	runtimeenv "github.com/kandev/kandev/internal/agent/runtime/environment"
)

func TestSetAppliedEnvironmentKeepsValueChangesObservedAfterTheRead(t *testing.T) {
	secret := runtimeenv.SecretReference("secret-1")
	fingerprint := runtimeenv.Fingerprint{"TOKEN": secret}
	var log environmentChangeLog
	execution := &AgentExecution{}
	readAt, end := log.begin()
	execution.setAppliedEnvironment(fingerprint, nil, readAt, log.since(readAt))
	end()

	execution.markAppliedReferencesChanged([]string{secret}, log.record([]string{secret}))
	readAt, end = log.begin()
	execution.setAppliedEnvironment(fingerprint, nil, readAt, log.since(readAt))
	end()
	if _, changed, _ := execution.appliedEnvironmentSnapshot(); len(changed) != 0 {
		t.Fatalf("changed = %v, want the change read by the reload cleared", changed)
	}

	readAt, end = log.begin()
	execution.markAppliedReferencesChanged([]string{secret}, log.record([]string{secret}))
	execution.setAppliedEnvironment(fingerprint, nil, readAt, log.since(readAt))
	end()
	if _, changed, _ := execution.appliedEnvironmentSnapshot(); !slices.Equal(changed, []string{"TOKEN"}) {
		t.Fatalf("changed = %v, want a rotation after the read kept", changed)
	}
}

func TestSetAppliedEnvironmentMarksANewReferenceChangedDuringTheCapture(t *testing.T) {
	oldSecret := runtimeenv.SecretReference("secret-a")
	newSecret := runtimeenv.SecretReference("secret-b")
	var log environmentChangeLog
	execution := &AgentExecution{}
	readAt, end := log.begin()
	execution.setAppliedEnvironment(runtimeenv.Fingerprint{"TOKEN": oldSecret}, nil, readAt, nil)
	end()

	// TOKEN is repointed to secret-b; the capture reads secret-b, then it rotates.
	readAt, end = log.begin()
	defer end()
	if execution.markAppliedReferencesChanged([]string{newSecret}, log.record([]string{newSecret})) {
		t.Fatal("secret-b matched the previous record, which never used it")
	}
	execution.setAppliedEnvironment(runtimeenv.Fingerprint{"TOKEN": newSecret}, nil, readAt, log.since(readAt))

	if _, changed, _ := execution.appliedEnvironmentSnapshot(); !slices.Equal(changed, []string{"TOKEN"}) {
		t.Fatalf("changed = %v, want TOKEN marked by the rotation during the capture", changed)
	}
}

func TestEnvironmentChangeLogKeepsChangesOnlyWhileACaptureIsInFlight(t *testing.T) {
	var log environmentChangeLog
	log.record([]string{"before"})
	readAt, end := log.begin()
	log.record([]string{"during"})
	if changes := log.since(readAt); len(changes) != 1 || !slices.Equal(changes[0].refs, []string{"during"}) {
		t.Fatalf("since = %#v, want only the change during the capture", changes)
	}
	end()
	end()
	if log.inFlight != 0 || log.changes != nil {
		t.Fatalf("log = %d in flight, %d changes; want released once and cleared", log.inFlight, len(log.changes))
	}
}
