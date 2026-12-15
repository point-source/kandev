package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
)

func TestWorkspaceProfileBindingPatchNotifiesChangedSlotsAfterCommit(t *testing.T) {
	f := newProfileBindingFixture(t)
	id := f.shared(t, "shared")
	type notification struct {
		workspaceID string
		slotIDs     []string
	}
	var got []notification
	f.service.SetProfileSecretBindingObserver(func(_ context.Context, workspaceID string, slotIDs []string) {
		got = append(got, notification{workspaceID: workspaceID, slotIDs: slotIDs})
	})

	_, err := f.service.PatchWorkspaceProfileSecretBindings(f.member, "slot-workspace", []models.ProfileSecretBindingPatch{f.patch(0, id, 0)})
	require.Error(t, err)
	require.Empty(t, got, "a rejected patch must not notify")

	_, err = f.service.PatchWorkspaceProfileSecretBindings(f.owner, "slot-workspace", []models.ProfileSecretBindingPatch{f.patch(0, id, 0)})
	require.NoError(t, err)
	require.Equal(t, []notification{{workspaceID: "slot-workspace", slotIDs: []string{f.patch(0, "", 0).SlotID}}}, got)
}
