package mtpservice

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

type receipt struct {
	Hash     string          `json:"hash"`
	Response json.RawMessage `json:"response"`
}

func requestKey(c application.Caller, op string) string {
	return "mtp:" + digest([]string{subject(c), op, c.RequestID})
}

// Memory/USB changes are performed once even if an unrelated repository commit
// races with the receipt. A failed durable commit cannot roll back USB I/O.
func command[T any](ctx context.Context, s *Service, c application.Caller, op string, q any, fn func() (T, error)) (T, error) {
	var zero, out T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	s.command.Lock()
	defer s.command.Unlock()
	key, hash := requestKey(c, op), digest(q)
	prepared := false
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.snapshot(ctx)
		if e != nil {
			return zero, e
		}
		saved, ok := snap.Receipt(key)
		rev := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if readErr != nil {
			return zero, failure(readErr)
		}
		if ok {
			var r receipt
			if json.Unmarshal(saved.Response, &r) != nil {
				return zero, apicore.InternalError()
			}
			if r.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			if json.Unmarshal(r.Response, &out) != nil {
				return zero, apicore.InternalError()
			}
			return out, nil
		}
		if !prepared {
			out, e = fn()
			if e != nil {
				return zero, e
			}
			prepared = true
		}
		if _, ok := any(out).(api.MutationReceipt); ok {
			accepted, err := next(rev)
			if err != nil {
				return zero, err
			}
			out = any(api.MutationReceipt{RequestId: c.RequestID, AcceptedRevision: accepted, CommitId: "cmt_" + accepted}).(T)
		}
		_, e = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Receipts: []repository.Receipt{{Key: key, Response: raw(receipt{hash, raw(out)}), ExpiresAt: s.options.Clock().Add(24 * time.Hour)}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return out, failure(e)
	}
	return zero, apicore.ResourceBusy()
}
func (s *Service) OpenMtpSession(ctx context.Context, c application.Caller, q api.OpenMtpSessionRequest) (api.MtpSession, error) {
	if e := s.check(ctx, c, "OpenMtpSessionRequest", q); e != nil {
		return api.MtpSession{}, e
	}
	return command(ctx, s, c, "openMtpSession", q, func() (api.MtpSession, error) {
		s.mu.Lock()
		id := s.devices[q.Body.DeviceId]
		old := s.sessions[id]
		s.mu.Unlock()
		if old != nil {
			v, e := s.get(c, id)
			if e != nil {
				return api.MtpSession{}, apicore.ResourceBusy()
			}
			if _, e = s.options.Backend.Storages(ctx, q.Body.DeviceId); e != nil {
				return api.MtpSession{}, s.backendError(id, e)
			}
			return v.dto, nil
		}
		devices, e := s.options.Backend.Devices(ctx)
		if e != nil {
			return api.MtpSession{}, failure(e)
		}
		found := false
		for _, v := range devices {
			if v.DeviceId == q.Body.DeviceId && v.Connected {
				found = true
			}
		}
		if !found {
			return api.MtpSession{}, apicore.NotFound()
		}
		if e = s.options.Backend.Open(ctx, q.Body.DeviceId); e != nil {
			return api.MtpSession{}, failure(e)
		}
		id, e = s.token("mtps_")
		if e != nil {
			_ = s.options.Backend.Close(ctx, q.Body.DeviceId)
			return api.MtpSession{}, e
		}
		v := api.MtpSession{SessionId: id, DeviceId: q.Body.DeviceId, Revision: "1", State: "open"}
		s.mu.Lock()
		s.sessions[id] = &session{dto: v, owner: subject(c), generation: 1}
		s.devices[q.Body.DeviceId] = id
		s.mu.Unlock()
		return v, nil
	})
}
func (s *Service) end(ctx context.Context, c application.Caller, id string, eject bool) (api.MtpSession, error) {
	v, e := s.get(c, id)
	if e != nil {
		return api.MtpSession{}, e
	}
	if v.active > 0 {
		return api.MtpSession{}, apicore.ResourceBusy()
	}
	if eject {
		e = s.options.Backend.Eject(ctx, v.dto.DeviceId)
	} else {
		e = s.options.Backend.Close(ctx, v.dto.DeviceId)
	}
	if e != nil {
		return api.MtpSession{}, s.backendError(id, e)
	}
	s.mu.Lock()
	stored := s.sessions[id]
	stored.dto.State = "closed"
	stored.generation++
	stored.dto.Revision = fmtRevision(stored.generation)
	delete(s.devices, stored.dto.DeviceId)
	out := stored.dto
	s.mu.Unlock()
	return out, nil
}
func (s *Service) CloseMtpSession(ctx context.Context, c application.Caller, q api.CloseMtpSessionRequest) (api.MutationReceipt, error) {
	if e := s.check(ctx, c, "CloseMtpSessionRequest", q); e != nil {
		return api.MutationReceipt{}, e
	}
	if q.Body.Id != q.Path.Id {
		return api.MutationReceipt{}, apicore.InvalidRequest()
	}
	return command(ctx, s, c, "closeMtpSession", q, func() (api.MutationReceipt, error) {
		_, e := s.end(ctx, c, q.Path.Id, false)
		return api.MutationReceipt{}, e
	})
}
func (s *Service) EjectMtpDevice(ctx context.Context, c application.Caller, q api.EjectMtpDeviceRequest) (api.MutationReceipt, error) {
	if e := s.check(ctx, c, "EjectMtpDeviceRequest", q); e != nil {
		return api.MutationReceipt{}, e
	}
	if q.Body.Id != q.Path.Id {
		return api.MutationReceipt{}, apicore.InvalidRequest()
	}
	return command(ctx, s, c, "ejectMtpDevice", q, func() (api.MutationReceipt, error) {
		_, e := s.end(ctx, c, q.Path.Id, true)
		return api.MutationReceipt{}, e
	})
}
func safeName(v string) bool {
	return v != "" && v != "." && v != ".." && !strings.ContainsAny(v, "/\\\x00") && path.Base(v) == v
}
func (s *Service) CreateMtpDirectory(ctx context.Context, c application.Caller, q api.CreateMtpDirectoryRequest) (api.MtpEntry, error) {
	if e := s.check(ctx, c, "CreateMtpDirectoryRequest", q); e != nil {
		return api.MtpEntry{}, e
	}
	if !safeName(q.Body.Name) {
		return api.MtpEntry{}, apicore.InvalidRequest()
	}
	return command(ctx, s, c, "createMtpDirectory", q, func() (api.MtpEntry, error) {
		v, e := s.get(c, q.Path.Id)
		if e != nil {
			return api.MtpEntry{}, e
		}
		if v.active > 0 {
			return api.MtpEntry{}, apicore.ResourceBusy()
		}
		storages, e := s.options.Backend.Storages(ctx, v.dto.DeviceId)
		if e != nil {
			return api.MtpEntry{}, s.backendError(q.Path.Id, e)
		}
		found := false
		for _, st := range storages {
			if st.StorageId == q.Body.StorageId {
				found = true
			}
		}
		if !found {
			return api.MtpEntry{}, apicore.NotFound()
		}
		parent := ""
		if q.Body.ParentEntryId != nil {
			parent = *q.Body.ParentEntryId
			tree, e := s.tree(ctx, v)
			if e != nil {
				return api.MtpEntry{}, e
			}
			p, ok := tree[parent]
			if !ok || p.Kind != "directory" || p.StorageId != q.Body.StorageId {
				return api.MtpEntry{}, apicore.NotFound()
			}
		}
		out, e := s.options.Backend.Mkdir(ctx, v.dto.DeviceId, q.Body.StorageId, parent, q.Body.Name)
		if e != nil {
			return out, s.backendError(q.Path.Id, e)
		}
		s.bump(q.Path.Id)
		return out, nil
	})
}
