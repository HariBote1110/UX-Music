package deviceservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type pageCursor struct {
	Query, Subject, Revision, After string
	Issued                          int64
}

func (s *Service) cursor(c application.Caller, q api.ListDevicesQuery, rev, after string) string {
	q.Cursor = nil
	q.Limit = nil
	q.SnapshotRevision = nil
	b := raw(pageCursor{digest(q), digest(c.Principal), rev, after, s.options.Clock().Unix()})
	m := hmac.New(sha256.New, s.cursorKey)
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// listedDeviceID returns the id a listed device must carry to match the
// contract pattern ^dev_.+$. Records migrated from the legacy app keep their
// raw legacy id as the storage key, so such ids get a dev_ prefix on read.
func listedDeviceID(stored string) string {
	if strings.HasPrefix(stored, "dev_") && len(stored) > len("dev_") {
		return stored
	}
	return "dev_" + stored
}

// deviceKey resolves an incoming device id to the key its record is stored under.
// Records migrated from the legacy app are stored under the raw legacy id while
// listDevices shows them as dev_<raw>, so both spellings resolve to the same record.
func deviceKey(snap repository.Snapshot, id string) (string, bool, error) {
	candidates := []string{id}
	if raw := strings.TrimPrefix(id, "dev_"); raw != id && raw != "" {
		candidates = append(candidates, raw)
	}
	for _, key := range candidates {
		_, ok, e := read[api.Device](snap, storage.Devices, key)
		if e != nil {
			return "", false, e
		}
		if ok {
			return key, true, nil
		}
	}
	return "", false, nil
}
func (s *Service) ListDevices(ctx context.Context, c application.Caller, r api.ListDevicesRequest) (api.DevicePage, error) {
	var out api.DevicePage
	if e := authorised(c); e != nil {
		return out, e
	}
	if e := s.validate("ListDevicesRequest", r); e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursorKey == nil {
		b, e := s.random(32)
		if e != nil {
			return out, e
		}
		s.cursorKey = b
	}
	q := api.ListDevicesQuery{}
	if r.Query != nil {
		q = *r.Query
	}
	if q.Filter != nil && *q.Filter != "" || q.Sort != nil && *q.Sort != "" {
		return out, apicore.InvalidRequest()
	}
	limit := 100
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 200 {
		return out, apicore.InvalidRequest()
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, failure(e)
	}
	defer snap.Close()
	rev := snap.Revision()
	if q.SnapshotRevision != nil && *q.SnapshotRevision != rev {
		return out, apicore.PreconditionFailed()
	}
	after := ""
	if q.Cursor != nil {
		parts := strings.Split(*q.Cursor, ".")
		if len(parts) != 2 || len(*q.Cursor) > 8192 {
			return out, apicore.CursorExpired()
		}
		b, e := base64.RawURLEncoding.DecodeString(parts[0])
		sig, e2 := base64.RawURLEncoding.DecodeString(parts[1])
		m := hmac.New(sha256.New, s.cursorKey)
		m.Write(b)
		var v pageCursor
		query := q
		query.Cursor = nil
		query.Limit = nil
		query.SnapshotRevision = nil
		if e != nil || e2 != nil || !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(b, &v) != nil || v.Query != digest(query) || v.Subject != digest(c.Principal) || v.Revision != rev || s.options.Clock().Sub(time.Unix(v.Issued, 0)) >= 15*time.Minute {
			return out, apicore.CursorExpired()
		}
		after = v.After
	}
	entities, more := snap.List(storage.Devices, repository.ListOptions{After: after, Limit: limit})
	if snap.Err() != nil {
		return out, failure(snap.Err())
	}
	out = api.DevicePage{Revision: rev, EventWatermark: rev, SnapshotCursor: s.cursor(c, q, rev, ""), Items: []api.Device{}}
	for _, entity := range entities {
		var d api.Device
		if json.Unmarshal(entity.Value, &d) != nil {
			return out, apicore.InternalError()
		}
		if d.DeviceId == "" {
			continue
		}
		d.DeviceId = listedDeviceID(d.DeviceId)
		out.Items = append(out.Items, d)
	}
	if more != "" {
		cursor := s.cursor(c, q, rev, entities[len(entities)-1].ID)
		out.NextCursor = &cursor
	}
	return out, nil
}
func patch(v any, target any) error {
	var p struct {
		Kind  string          `json:"kind"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw(v), &p) != nil {
		return apicore.InvalidRequest()
	}
	switch p.Kind {
	case "set":
		if json.Unmarshal(p.Value, target) != nil {
			return apicore.InvalidRequest()
		}
		return nil
	case "clear":
		if json.Unmarshal([]byte(`""`), target) == nil {
			return nil
		}
		if json.Unmarshal([]byte(`[]`), target) == nil {
			return nil
		}
	}
	return apicore.InvalidRequest()
}
func (s *Service) UpdateDevice(ctx context.Context, c application.Caller, r api.UpdateDeviceRequest) (api.Device, error) {
	if e := authorised(c); e != nil {
		return api.Device{}, e
	}
	if !c.Principal.Scopes.Has("devices.manage") {
		return api.Device{}, apicore.PermissionDenied()
	}
	if e := s.validate("UpdateDeviceRequest", r); e != nil {
		return api.Device{}, e
	}
	return mutate(ctx, s, c, "updateDevice", r, func(snap repository.Snapshot, rev string, q *repository.CommitRequest) (api.Device, error) {
		key, found, e := deviceKey(snap, r.Path.Id)
		if e != nil {
			return api.Device{}, e
		}
		if !found {
			return api.Device{}, apicore.NotFound()
		}
		d, _, e := read[api.Device](snap, storage.Devices, key)
		if e != nil {
			return d, e
		}
		if d.Revision != r.Body.ExpectedRevision {
			return d, conflict(d.Revision)
		}
		if r.Body.DisplayName != nil {
			if e = patch(r.Body.DisplayName, &d.DisplayName); e != nil {
				return d, e
			}
		}
		if r.Body.ReportRelayDeviceIds != nil {
			if e = patch(r.Body.ReportRelayDeviceIds, &d.ReportRelayDeviceIds); e != nil {
				return d, e
			}
		}
		if r.Body.Scopes != nil {
			if e = patch(r.Body.Scopes, &d.Scopes); e != nil {
				return d, e
			}
			for _, scope := range d.Scopes {
				if !apicore.DefaultDeviceGrant().Has(string(scope)) {
					return d, apicore.InvalidRequest()
				}
			}
			cr, ok, e := read[api.CredentialRecord](snap, storage.Credentials, key)
			if e != nil {
				return d, e
			}
			if !ok {
				return d, apicore.PreconditionFailed()
			}
			cr.Scopes = d.Scopes
			cr.DeviceId = listedDeviceID(key)
			if e = s.validate("CredentialRecord", cr); e != nil {
				return d, e
			}
			put(q, storage.Credentials, key, cr)
		}
		d.Revision = rev
		d.DeviceId = listedDeviceID(key)
		if e = s.validate("Device", d); e != nil {
			return d, e
		}
		put(q, storage.Devices, key, d)
		return d, nil
	})
}
func assignment(snap repository.Snapshot) (api.SidecarAssignment, error) {
	v, ok, e := read[api.SidecarAssignmentRecord](snap, storage.SidecarAssignment, storage.SingletonID)
	if !ok {
		v.Revision = "0"
	}
	return api.SidecarAssignment{Revision: v.Revision, PrimaryReceiverDeviceId: v.PrimaryReceiverDeviceId}, e
}
func (s *Service) GetSidecarAssignment(ctx context.Context, c application.Caller, _ api.GetSidecarAssignmentRequest) (api.SidecarAssignment, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.SidecarAssignment{}, failure(e)
	}
	defer snap.Close()
	return assignment(snap)
}
func (s *Service) SetSidecarAssignment(ctx context.Context, c application.Caller, r api.SetSidecarAssignmentRequest) (api.SidecarAssignment, error) {
	if e := local(c); e != nil {
		return api.SidecarAssignment{}, e
	}
	if e := s.validate("SetSidecarAssignmentRequest", r); e != nil {
		return api.SidecarAssignment{}, e
	}
	return mutate(ctx, s, c, "setSidecarAssignment", r, func(snap repository.Snapshot, rev string, q *repository.CommitRequest) (api.SidecarAssignment, error) {
		v, e := assignment(snap)
		if e != nil {
			return v, e
		}
		if v.Revision != r.Body.ExpectedRevision {
			return v, conflict(v.Revision)
		}
		id := r.Body.PrimaryReceiverDeviceId
		if id != "" {
			key, found, e := deviceKey(snap, id)
			if e != nil {
				return v, e
			}
			d, ok, e := read[api.Device](snap, storage.Devices, key)
			if e != nil {
				return v, e
			}
			if !found || !ok || d.RevokedAt != nil || !s.options.Clock().Before(d.CredentialExpiresAt) {
				return v, apicore.NotFound()
			}
			listed := listedDeviceID(key)
			v.PrimaryReceiverDeviceId = &listed
		} else {
			v.PrimaryReceiverDeviceId = nil
		}
		v.Revision = rev
		put(q, storage.SidecarAssignment, storage.SingletonID, api.SidecarAssignmentRecord{Revision: rev, PrimaryReceiverDeviceId: v.PrimaryReceiverDeviceId})
		return v, nil
	})
}
func (s *Service) GetNetworkStatus(ctx context.Context, c application.Caller, _ api.GetNetworkStatusRequest) (api.NetworkStatus, error) {
	var out api.NetworkStatus
	if e := local(c); e != nil {
		return out, e
	}
	if s.options.Network == nil || (s.options.TLSIdentity == nil && s.options.TLSPin == nil) {
		return out, apicore.DependencyUnavailable()
	}
	v, e := s.options.Network.Status(ctx)
	if e != nil {
		return out, failure(e)
	}
	var pin string
	if s.options.TLSIdentity != nil {
		pin = s.options.TLSIdentity.SPKIFingerprint()
	} else {
		pin, e = s.options.TLSPin(ctx)
	}
	if e != nil {
		return out, failure(e)
	}
	if e = s.validate("SPKIFingerprint", pin); e != nil {
		return out, apicore.InternalError()
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, failure(e)
	}
	defer snap.Close()
	v.SpkiFingerprint = &pin
	interfaces, e := s.options.Interfaces.List(ctx)
	if e != nil {
		return out, failure(e)
	}
	v.Interfaces = &interfaces
	peers, e := s.networkPeers(snap)
	if e != nil {
		return out, e
	}
	v.Peers = &peers
	v.Revision = snap.Revision()
	v.TlsRequired = true
	if v.Addresses == nil {
		v.Addresses = []string{}
	}
	if e = s.validate("NetworkStatus", v); e != nil {
		return out, apicore.InternalError()
	}
	return v, nil
}
