package syncrunner

import (
	"fmt"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

func jobItems(t *testing.T, h *host, j api.Job) []api.JobItem {
	t.Helper()
	page, err := h.jobs.ListJobItems(background, apicore.LocalPrincipal(), j.JobId, api.JobItemQuery{})
	require(t, err)
	validate(t, "JobItemPage", page)
	return page.Items
}
func TestSyncItemResults(t *testing.T) {
	t.Run("transfer", func(t *testing.T) {
		a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
		pair(t, a, b)
		seed(t, b, storage.Tracks, "remote", fixtureTrack("remote"))
		j := targetRun(t, a, b.id, "pull", true, "items")
		items := jobItems(t, a, j)
		if len(items) != len([]string{b.id}) || items[0].Result == nil {
			t.Fatal("transfer item result absent")
		}
		value, err := items[0].Result.AsSyncTransferItemResult()
		require(t, err)
		validate(t, "SyncTransferItemResult", value)
		if value.PeerDeviceId != b.id || value.Direction != "pull" || value.Imported != len([]string{"remote"}) || value.Deferred != 0 || value.Rejected != 0 {
			t.Fatal(value)
		}
	})
	t.Run("rejections", func(t *testing.T) {
		a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
		pair(t, a, b)
		count := 50 + 1
		ids := map[string]bool{}
		for i := 0; i < count; i++ {
			id := fmt.Sprintf("rejected_%03d", i)
			ids[id] = true
			seed(t, a, storage.Tracks, id, fixtureTrack(id))
		}
		a.peer.rewrite = func(r api.SyncImportResult) api.SyncImportResult {
			for i := range r.Items {
				r.Items[i].Status = "rejected"
				err := apicore.PermissionDenied().ErrorDTO()
				r.Items[i].Error = &err
			}
			return r
		}
		j := targetRun(t, a, b.id, "push", true, "reject-items")
		items := jobItems(t, a, j)
		if len(items) != 1 || items[0].Result == nil {
			t.Fatal("rejection item result absent")
		}
		value, err := items[0].Result.AsSyncTransferItemResult()
		require(t, err)
		validate(t, "SyncTransferItemResult", value)
		archive, err := a.service.TransferArchive(background, apicore.LocalPrincipal(), j.JobId)
		require(t, err)
		if value.Rejected != count || value.Rejections == nil || len(*value.Rejections) != min(count, 50) || len(archive) != 1 || len(archive[0].Rejected) != count {
			t.Fatal("rejection archive or bounded summary lost")
		}
		seen := map[string]bool{}
		for _, r := range *value.Rejections {
			if !ids[r.EntityId] || seen[r.EntityId] || r.Code != "permission_denied" {
				t.Fatal(r)
			}
			seen[r.EntityId] = true
		}
	})
	t.Run("pause", func(t *testing.T) {
		a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
		pair(t, a, b)
		a.peer.unreachable = true
		j := targetRun(t, a, b.id, "pull", true, "paused-items")
		items := jobItems(t, a, j)
		if len(items) != 1 || items[0].Result == nil {
			t.Fatal("paused item result absent")
		}
		value, err := items[0].Result.AsSyncTransferItemResult()
		require(t, err)
		validate(t, "SyncTransferItemResult", value)
		if value.PauseReason == nil || *value.PauseReason != "peerUnreachable" {
			t.Fatal(value)
		}
	})
	t.Run("proposal", func(t *testing.T) {
		a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
		pair(t, a, b)
		tr := fixtureTrack("proposal")
		seed(t, a, storage.Tracks, tr.Id, tr)
		replacement := tr
		replacement.Title = "changed"
		initial, err := a.service.ProposeSyncMutation(background, device(b.id, "proposal-result"), proposal(t, replacement, a.id, tr.Revision))
		require(t, err)
		j := waitJob(t, a, initial.JobId)
		check := func(cancelled bool) {
			items := jobItems(t, a, j)
			if len(items) != 1 || items[0].Result == nil {
				t.Fatal("proposal item result absent")
			}
			value, err := items[0].Result.AsSyncProposalItemResult()
			require(t, err)
			validate(t, "SyncProposalItemResult", value)
			got, ok := getTrack(t, a, tr.Id)
			if !ok || value.EntityId != tr.Id || value.AppliedOwnerRevision == nil || *value.AppliedOwnerRevision != got.Revision {
				t.Fatal(value)
			}
			if cancelled && (value.CancelOutcome == nil || *value.CancelOutcome != "tooLate") {
				t.Fatal("item lost late cancellation", value)
			}
		}
		check(false)
		j, err = a.service.CancelAppliedProposal(background, local("late-result"), j.JobId)
		require(t, err)
		check(true)
	})
}
