package offline

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type pageQuery struct {
	Cursor           *string `json:"cursor"`
	Limit            *int    `json:"limit"`
	PlanRevision     *string `json:"planRevision"`
	SnapshotRevision *string `json:"snapshotRevision"`
	Filter           *string `json:"filter"`
	Sort             *string `json:"sort"`
}
type pageCursor struct {
	Plan, Resource, Revision, Subject string
	Offset                            int
	IssuedAt                          time.Time
}

func subject(c application.Caller) string {
	scopes := []string{}
	for name := range c.Principal.Scopes {
		scopes = append(scopes, name)
	}
	slices.Sort(scopes)
	return string(encode([]any{c.Principal.Kind, c.Principal.DeviceID, c.Principal.CredentialGeneration, scopes}))
}

// cursorExpired reports whether a page cursor is outside its lifetime. A
// cursor issued in the future (the clock moved backwards after issuance) is
// expired too; it must not stay valid until the clock catches up.
func (s *Service) cursorExpired(v pageCursor) bool {
	age := s.options.Clock().Sub(v.IssuedAt)
	return age < 0 || age > 15*time.Minute
}
func (s *Service) cursor(c application.Caller, p api.OfflinePlaybackPlan, resource string, offset int) string {
	b := encode(pageCursor{p.PlanId, resource, p.PlanRevision, subject(c), offset, s.options.Clock()})
	m := hmac.New(sha256.New, s.cursorKey[:])
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func (s *Service) page(c application.Caller, p api.OfflinePlaybackPlan, resource string, query any) (int, int, error) {
	var q pageQuery
	if query != nil {
		if e := json.Unmarshal(encode(query), &q); e != nil {
			return 0, 0, apicore.InvalidRequest()
		}
	}
	limit := 200
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 200 || q.Filter != nil && *q.Filter != "" || q.Sort != nil && *q.Sort != "" {
		return 0, 0, apicore.InvalidRequest()
	}
	if q.PlanRevision != nil && *q.PlanRevision != p.PlanRevision || q.SnapshotRevision != nil && *q.SnapshotRevision != p.PlanRevision {
		return 0, 0, precondition("revision_mismatch")
	}
	if q.Cursor == nil || *q.Cursor == p.PlanId {
		return 0, limit, nil
	}
	parts := strings.Split(*q.Cursor, ".")
	if len(parts) != 2 || len(*q.Cursor) > 8192 {
		return 0, 0, apicore.CursorExpired()
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[0])
	sig, e2 := base64.RawURLEncoding.DecodeString(parts[1])
	m := hmac.New(sha256.New, s.cursorKey[:])
	m.Write(b)
	var v pageCursor
	if e != nil || e2 != nil || !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(b, &v) != nil || v.Plan != p.PlanId || v.Resource != resource || v.Revision != p.PlanRevision || v.Subject != subject(c) || v.Offset < 0 || s.cursorExpired(v) {
		return 0, 0, apicore.CursorExpired()
	}
	return v.Offset, limit, nil
}

// open loads the plan from one repository snapshot and leaves the snapshot
// open: list reads must page the manifest from the same snapshot that
// produced the plan, or a concurrent revision can mix revisions.
func (s *Service) open(ctx context.Context, c application.Caller, id string, query any) (repository.Snapshot, api.OfflinePlaybackPlan, api.OfflinePlanRecord, error) {
	if e := scope(c, "playback.read"); e != nil {
		return nil, api.OfflinePlaybackPlan{}, api.OfflinePlanRecord{}, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return nil, api.OfflinePlaybackPlan{}, api.OfflinePlanRecord{}, e
	}
	p, r, e := s.planAt(snap, id)
	if e == nil {
		e = valid(r)
	}
	if e == nil {
		_, _, e = s.page(c, p, "plan", query)
	}
	if e != nil {
		snap.Close()
		return nil, p, r, e
	}
	return snap, p, r, nil
}
func (s *Service) get(ctx context.Context, c application.Caller, id string, query any) (api.OfflinePlaybackPlan, api.OfflinePlanRecord, error) {
	snap, p, r, e := s.open(ctx, c, id, query)
	if snap != nil {
		defer snap.Close()
	}
	return p, r, e
}
func (s *Service) GetOfflinePlaybackPlan(ctx context.Context, c application.Caller, r api.GetOfflinePlaybackPlanRequest) (api.OfflinePlaybackPlan, error) {
	p, _, e := s.get(ctx, c, r.Path.Id, r.Query)
	return p, e
}

func window[T any](snap repository.Snapshot, col, id string, total, offset, limit int) ([]T, int, error) {
	if offset > total {
		return nil, 0, apicore.CursorExpired()
	}
	end := min(offset+limit, total)
	items := make([]T, 0, end-offset)
	for cursor := offset; cursor < end; {
		index := cursor / 200
		b, ok := snap.Get(col, pageID(id, index))
		if !ok {
			if e := snap.Err(); e != nil {
				return nil, 0, e
			}
			return nil, 0, apicore.InternalError()
		}
		var page struct {
			Items []T `json:"items"`
		}
		if e := json.Unmarshal(b, &page); e != nil {
			return nil, 0, e
		}
		start := cursor % 200
		count := min(end-cursor, len(page.Items)-start)
		if count <= 0 {
			return nil, 0, apicore.InternalError()
		}
		items = append(items, page.Items[start:start+count]...)
		cursor += count
	}
	return items, end, snap.Err()
}
func (s *Service) ListOfflinePlanEntries(ctx context.Context, c application.Caller, r api.ListOfflinePlanEntriesRequest) (api.OfflineManifestPage, error) {
	snap, p, _, e := s.open(ctx, c, r.Path.Id, nil)
	if e != nil {
		return api.OfflineManifestPage{}, e
	}
	defer snap.Close()
	offset, limit, e := s.page(c, p, "entries", r.Query)
	if e != nil {
		return api.OfflineManifestPage{}, e
	}
	items, end, e := window[api.OfflineManifestEntry](snap, storage.OfflineManifestPages, p.PlanId, p.EntryCount, offset, limit)
	if e != nil {
		return api.OfflineManifestPage{}, e
	}
	page := api.OfflineManifestPage{Items: items, Revision: p.PlanRevision, SnapshotCursor: s.cursor(c, p, "entries", offset), EventWatermark: snap.Revision()}
	if end < p.EntryCount {
		page.NextCursor = pointer(s.cursor(c, p, "entries", end))
	}
	return page, nil
}
func (s *Service) ListOfflinePlanTransitions(ctx context.Context, c application.Caller, r api.ListOfflinePlanTransitionsRequest) (api.OfflineTransitionPage, error) {
	snap, p, _, e := s.open(ctx, c, r.Path.Id, nil)
	if e != nil {
		return api.OfflineTransitionPage{}, e
	}
	defer snap.Close()
	offset, limit, e := s.page(c, p, "transitions", r.Query)
	if e != nil {
		return api.OfflineTransitionPage{}, e
	}
	total := p.EntryCount * 6 * len(actionNames)
	items, end, e := window[api.OfflineTransition](snap, storage.OfflineTransitionPages, p.PlanId, total, offset, limit)
	if e != nil {
		return api.OfflineTransitionPage{}, e
	}
	page := api.OfflineTransitionPage{Items: items, Revision: p.PlanRevision, SnapshotCursor: s.cursor(c, p, "transitions", offset), EventWatermark: snap.Revision()}
	if end < total {
		page.NextCursor = pointer(s.cursor(c, p, "transitions", end))
	}
	return page, nil
}
