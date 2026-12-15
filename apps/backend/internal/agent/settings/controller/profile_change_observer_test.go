package controller

import (
	"context"
	"testing"
)

func TestUpdateProfileNotifiesChangeObserverOnlyOnSuccess(t *testing.T) {
	ctrl, repo := newSQLiteBackedController(t)
	ctx := context.Background()
	candidate := seedCandidateProfile(t, repo, "Candidate")
	seedDynamicReference(t, repo, candidate.ID, "Live selector")
	var notified []string
	ctrl.SetProfileChangeObserver(func(_ context.Context, profileID string) {
		notified = append(notified, profileID)
	})

	disabled := false
	if _, err := ctrl.UpdateProfile(ctx, UpdateProfileRequest{ID: candidate.ID, Enabled: &disabled}); err == nil {
		t.Fatal("disabling a referenced profile should fail")
	}
	if len(notified) != 0 {
		t.Fatalf("failed update notified %v", notified)
	}

	name := "Renamed"
	if _, err := ctrl.UpdateProfile(ctx, UpdateProfileRequest{ID: candidate.ID, Name: &name}); err != nil {
		t.Fatalf("rename profile: %v", err)
	}
	if len(notified) != 1 || notified[0] != candidate.ID {
		t.Fatalf("notified = %v, want [%s]", notified, candidate.ID)
	}
}
