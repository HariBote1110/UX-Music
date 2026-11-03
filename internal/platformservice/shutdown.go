package platformservice

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

type storedReceipt struct {
	Hash     string              `json:"hash"`
	Response api.MutationReceipt `json:"response"`
}

func (s *Service) ShutdownLocalInstance(ctx context.Context, c application.Caller, r api.ShutdownLocalInstanceRequest) (api.MutationReceipt, error) {
	var zero api.MutationReceipt
	if e := local(c); e != nil {
		return zero, e
	}
	if c.RequestID == "" || r.Body.DrainDeadlineMilliseconds < 1 || r.Body.DrainDeadlineMilliseconds > 900000 {
		return zero, apicore.InvalidRequest()
	}
	if e := ctx.Err(); e != nil {
		return zero, failure(e)
	}
	key, hash := requestKey(c, "shutdownLocalInstance"), digest(r)
	s.mu.Lock()
	if old, ok := s.shutdownInputs[key]; ok && old != hash {
		s.mu.Unlock()
		return zero, apicore.PreconditionFailed()
	}
	if done := s.shutdownDone; done != nil {
		s.shutdownInputs[key] = hash
		s.mu.Unlock()
		select {
		case <-done:
			s.mu.Lock()
			v, e := s.shutdownReceipt, s.shutdownErr
			s.mu.Unlock()
			return v, e
		case <-ctx.Done():
			return zero, failure(ctx.Err())
		}
	}
	if s.options.Shutdown == nil || s.options.Repository == nil {
		s.mu.Unlock()
		return zero, apicore.CapabilityUnavailable()
	}
	receipt, replay, e := s.acceptShutdown(ctx, c, key, hash)
	if e != nil {
		s.mu.Unlock()
		return zero, e
	}
	if replay {
		s.mu.Unlock()
		return receipt, nil
	}
	s.shutdownReceipt = receipt
	s.shutdownDone = make(chan struct{})
	s.shutdownInputs[key] = hash
	// No grant may be issued after acceptance, including an outstanding dialog.
	if s.dialogCancel != nil {
		s.dialogCancel()
	}
	clear(s.grants)
	clear(s.selections)
	done := s.shutdownDone
	s.mu.Unlock()
	// A disconnected requester must not interrupt the process-wide drain.
	drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(r.Body.DrainDeadlineMilliseconds)*time.Millisecond)
	e = failure(s.options.Shutdown.Drain(drainCtx))
	cancel()
	s.mu.Lock()
	s.shutdownErr = e
	close(done)
	s.mu.Unlock()
	return receipt, e
}

// acceptShutdown persists the receipt before Drain can close the repository.
// There are no changed entities, so this commit has no ChangeLog entries.
func (s *Service) acceptShutdown(ctx context.Context, c application.Caller, key, hash string) (api.MutationReceipt, bool, error) {
	var zero api.MutationReceipt
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, false, failure(e)
		}
		existing, ok := snap.Receipt(key)
		revision := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			return zero, false, failure(readErr)
		}
		if ok {
			var stored storedReceipt
			if json.Unmarshal(existing.Response, &stored) != nil {
				return zero, false, apicore.InternalError()
			}
			if stored.Hash != hash {
				return zero, false, apicore.PreconditionFailed()
			}
			return stored.Response, true, nil
		}
		n, e := strconv.ParseUint(revision, 10, 64)
		if e != nil || n == math.MaxUint64 {
			return zero, false, apicore.ResourceBusy()
		}
		id, e := s.randomID("commit_")
		if e != nil {
			return zero, false, e
		}
		receipt := api.MutationReceipt{AcceptedRevision: strconv.FormatUint(n+1, 10), CommitId: id, RequestId: c.RequestID}
		body, e := json.Marshal(storedReceipt{hash, receipt})
		if e != nil {
			return zero, false, apicore.InternalError()
		}
		_, e = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Receipts: []repository.Receipt{{Key: key, Response: body}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return zero, false, failure(e)
		}
		return receipt, false, nil
	}
	return zero, false, apicore.ResourceBusy()
}
