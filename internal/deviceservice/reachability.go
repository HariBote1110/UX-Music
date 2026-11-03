package deviceservice

import (
	"context"
	"errors"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func peerReachable(p api.PeerAuthorisationRecord, now time.Time) bool {
	if p.Reachability.LastSeenAt == nil {
		return false
	}
	age := now.Sub(*p.Reachability.LastSeenAt)
	return age >= 0 && age < 10*time.Minute
}

// Only previously pinned peers gain persisted reachability from discovery.
func (s *Service) observePeer(ctx context.Context, host Host) error {
	changed, err := func() (bool, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		for attempt := 0; attempt < 8; attempt++ {
			snap, err := s.options.Repository.Snapshot(ctx)
			if err != nil {
				return false, failure(err)
			}
			p, ok, err := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, host.DeviceID)
			revision := snap.Revision()
			snap.Close()
			if err != nil {
				return false, err
			}
			if !ok || p.Reachability.SpkiFingerprint == nil || host.Fingerprint != *p.Reachability.SpkiFingerprint {
				return false, nil
			}
			now := s.options.Clock().UTC()
			transition := !peerReachable(p, now)
			p.Reachability.LastSeenAt = &now
			p.Reachability.Addresses = []string{host.Address}
			q := repository.CommitRequest{ExpectedRevision: revision}
			put(&q, storage.PeerAuthorisations, p.DeviceId, p)
			_, err = s.options.Repository.Commit(ctx, q)
			if errors.Is(err, repository.ErrRevisionConflict) {
				continue
			}
			return transition && err == nil, failure(err)
		}
		return false, apicore.ResourceBusy()
	}()
	if err == nil && changed && s.options.OnPeerReachable != nil {
		s.options.OnPeerReachable(host.DeviceID)
	}
	return err
}
