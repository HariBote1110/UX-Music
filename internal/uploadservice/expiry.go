package uploadservice

import (
	"context"
	"errors"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// ExpireUploads expires open records and reclaims orphan staging files.
// Call it at boot before accepting requests, then periodically.
func (s *Service) ExpireUploads(ctx context.Context) (int, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return 0, failure(e)
		}
		rows, e := all(snap)
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		snap.Close()
		if e != nil {
			return 0, e
		}
		keep := map[string]bool{}
		count := 0
		// A record whose staging metadata is unreadable must not abort the
		// whole run (every later run would fail the same way and nothing
		// would ever expire). Its reference is unknown, so the keep set is
		// incomplete: records still expire, but staging cleanup is skipped
		// for this run rather than risking a live upload's file.
		keepComplete := true
		for _, u := range rows {
			m, e := metadata(u)
			if e != nil {
				keepComplete = false
			}
			if u.State == "open" && s.o.Clock().Before(u.ExpiresAt) {
				if e == nil {
					keep[m.Ref] = true
				}
				continue
			}

			if u.State == "open" {
				u.State = "expired"
				put(&q, storage.Uploads, u.UploadId, u)
				count++
			}
		}
		if count > 0 {
			q.Receipts = []repository.Receipt{{Key: "uploadservice:expiry:" + digest([]any{q.ExpectedRevision, s.o.Clock()}), Response: raw(count)}}
			_, e = s.o.Repository.Commit(ctx, q)
			if errors.Is(e, repository.ErrRevisionConflict) {
				continue
			}
			if e != nil {
				return 0, failure(e)
			}
		}
		if !keepComplete {
			return count, nil
		}
		refs, e := s.o.Store.ListStaging(ctx)
		if e != nil {
			return count, failure(e)
		}
		for _, ref := range refs {
			if !keep[ref] {
				if e = s.o.Store.RemoveStaging(ctx, ref); e != nil {
					return count, failure(e)
				}
			}
		}
		return count, nil
	}
	return 0, apicore.ResourceBusy()
}
