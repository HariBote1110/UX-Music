package mtpservice

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

type cachedPage struct {
	Binding                       string
	Generation                    uint64
	Expires                       time.Time
	Items                         json.RawMessage
	Offset                        int
	Revision, Watermark, Snapshot string
}

func fmtRevision(n uint64) string { return strconv.FormatUint(n, 10) }
func page[T any](ctx context.Context, s *Service, c application.Caller, resource string, q api.MtpEntryQuery, generation uint64, fetch func() ([]T, error)) ([]T, cachedPage, *string, error) {
	var zero []T
	cursor := q.Cursor
	q.Cursor = nil
	if q.Filter != nil || q.Sort != nil {
		return zero, cachedPage{}, nil, apicore.InvalidRequest()
	}
	limit := 100
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 200 {
		return zero, cachedPage{}, nil, apicore.InvalidRequest()
	}
	key := digest([]any{subject(c), resource, q})
	var p cachedPage
	// One repository snapshot supplies the request watermark and revision.
	snap, e := s.snapshot(ctx)
	if e != nil {
		return zero, p, nil, e
	}
	rev := snap.Revision()
	readErr := snap.Err()
	snap.Close()
	if readErr != nil {
		return zero, p, nil, failure(readErr)
	}
	if cursor != nil {
		s.mu.Lock()
		p = s.pages[*cursor]
		s.mu.Unlock()
		if p.Binding == "" || !s.options.Clock().Before(p.Expires) || p.Generation != generation {
			return zero, p, nil, apicore.CursorExpired()
		}
		if p.Binding != key {
			return zero, p, nil, apicore.InvalidRequest()
		}
	} else {
		revision := fmtRevision(generation)
		if q.SnapshotRevision != nil && *q.SnapshotRevision != revision {
			return zero, p, nil, apicore.RevisionConflict()
		}
		items, e := fetch()
		if e != nil {
			return zero, p, nil, e
		}
		if items == nil {
			items = []T{}
		}
		token, e := s.token("mtpc_")
		if e != nil {
			return zero, p, nil, e
		}
		p = cachedPage{Binding: key, Generation: generation, Expires: s.options.Clock().Add(15 * time.Minute), Items: raw(items), Revision: revision, Watermark: rev, Snapshot: token}
		s.mu.Lock()
		for k, v := range s.pages {
			if !s.options.Clock().Before(v.Expires) {
				delete(s.pages, k)
			}
		}
		s.pages[token] = p
		s.mu.Unlock()
	}
	var all []T
	if json.Unmarshal(p.Items, &all) != nil {
		return zero, p, nil, apicore.InternalError()
	}
	end := p.Offset + limit
	if end > len(all) {
		end = len(all)
	}
	items := all[p.Offset:end]
	var next *string
	if end < len(all) {
		token, e := s.token("mtpc_")
		if e != nil {
			return zero, p, nil, e
		}
		n := p
		n.Offset = end
		s.mu.Lock()
		s.pages[token] = n
		s.mu.Unlock()
		next = &token
	}
	return items, p, next, nil
}
func (s *Service) ListMtpDevices(ctx context.Context, c application.Caller, q api.ListMtpDevicesRequest) (api.MtpDevicePage, error) {
	if e := s.check(ctx, c, "ListMtpDevicesRequest", q); e != nil {
		return api.MtpDevicePage{}, e
	}
	query := api.MtpEntryQuery{}
	if q.Query != nil {
		query = api.MtpEntryQuery{Cursor: q.Query.Cursor, Limit: q.Query.Limit, Filter: q.Query.Filter, Sort: q.Query.Sort, SnapshotRevision: q.Query.SnapshotRevision}
	}
	items, p, n, e := page(ctx, s, c, "devices", query, 1, func() ([]api.MtpDevice, error) {
		v, e := s.options.Backend.Devices(ctx)
		sort.Slice(v, func(i, j int) bool { return v[i].DeviceId < v[j].DeviceId })
		return v, failure(e)
	})
	return api.MtpDevicePage{Items: items, Revision: p.Revision, EventWatermark: p.Watermark, SnapshotCursor: p.Snapshot, NextCursor: n}, e
}
func (s *Service) ListMtpStorages(ctx context.Context, c application.Caller, q api.ListMtpStoragesRequest) (api.MtpStoragePage, error) {
	if e := s.check(ctx, c, "ListMtpStoragesRequest", q); e != nil {
		return api.MtpStoragePage{}, e
	}
	v, e := s.get(c, q.Path.Id)
	if e != nil {
		return api.MtpStoragePage{}, e
	}
	query := api.MtpEntryQuery{}
	if q.Query != nil {
		query = api.MtpEntryQuery{Cursor: q.Query.Cursor, Limit: q.Query.Limit, Filter: q.Query.Filter, Sort: q.Query.Sort, SnapshotRevision: q.Query.SnapshotRevision}
	}
	// Probe cached pages as well to detect disconnected devices.
	storages, e := s.options.Backend.Storages(ctx, v.dto.DeviceId)
	if e != nil {
		return api.MtpStoragePage{}, s.backendError(q.Path.Id, e)
	}
	items, p, n, e := page(ctx, s, c, "storages/"+q.Path.Id, query, v.generation, func() ([]api.MtpStorage, error) {
		sort.Slice(storages, func(i, j int) bool { return storages[i].StorageId < storages[j].StorageId })
		return storages, nil
	})
	if e == nil {
		current, checkErr := s.get(c, q.Path.Id)
		if checkErr != nil {
			return api.MtpStoragePage{}, checkErr
		}
		if current.generation != v.generation {
			return api.MtpStoragePage{}, apicore.CursorExpired()
		}
	}
	return api.MtpStoragePage{Items: items, Revision: p.Revision, EventWatermark: p.Watermark, SnapshotCursor: p.Snapshot, NextCursor: n}, e
}
func (s *Service) ListMtpEntries(ctx context.Context, c application.Caller, q api.ListMtpEntriesRequest) (api.MtpEntryPage, error) {
	if e := s.check(ctx, c, "ListMtpEntriesRequest", q); e != nil {
		return api.MtpEntryPage{}, e
	}
	v, e := s.get(c, q.Path.Id)
	if e != nil {
		return api.MtpEntryPage{}, e
	}
	query := api.MtpEntryQuery{}
	if q.Query != nil {
		query = api.MtpEntryQuery(*q.Query)
	}
	// Probe even for cached pages: a disconnected session must never serve data.
	storages, e := s.options.Backend.Storages(ctx, v.dto.DeviceId)
	if e != nil {
		return api.MtpEntryPage{}, s.backendError(q.Path.Id, e)
	}
	storage := ""
	if len(storages) > 0 {
		storage = storages[0].StorageId
	}
	if query.StorageId != nil {
		storage = *query.StorageId
	}
	found := false
	for _, st := range storages {
		if st.StorageId == storage {
			found = true
		}
	}
	if !found {
		return api.MtpEntryPage{}, apicore.NotFound()
	}
	parent := ""
	if query.ParentEntryId != nil {
		parent = *query.ParentEntryId
		tree, e := s.tree(ctx, v)
		if e != nil {
			return api.MtpEntryPage{}, e
		}
		p, ok := tree[parent]
		if !ok || p.Kind != "directory" || p.StorageId != storage {
			return api.MtpEntryPage{}, apicore.NotFound()
		}
	}
	items, p, n, e := page(ctx, s, c, "entries/"+q.Path.Id, query, v.generation, func() ([]api.MtpEntry, error) {
		out, e := s.options.Backend.Entries(ctx, v.dto.DeviceId, storage, parent)
		sort.Slice(out, func(i, j int) bool { return out[i].EntryId < out[j].EntryId })
		return out, s.backendError(q.Path.Id, e)
	})
	if e == nil {
		current, checkErr := s.get(c, q.Path.Id)
		if checkErr != nil {
			return api.MtpEntryPage{}, checkErr
		}
		if current.generation != v.generation {
			return api.MtpEntryPage{}, apicore.CursorExpired()
		}
	}
	return api.MtpEntryPage{Items: items, Revision: p.Revision, EventWatermark: p.Watermark, SnapshotCursor: p.Snapshot, NextCursor: n}, e
}
func (s *Service) tree(ctx context.Context, v session) (map[string]api.MtpEntry, error) {
	storages, e := s.options.Backend.Storages(ctx, v.dto.DeviceId)
	if e != nil {
		return nil, s.backendError(v.dto.SessionId, e)
	}
	out := map[string]api.MtpEntry{}
	var walk func(string, string) error
	walk = func(storage, parent string) error {
		if e := ctx.Err(); e != nil {
			return failure(e)
		}
		entries, e := s.options.Backend.Entries(ctx, v.dto.DeviceId, storage, parent)
		if e != nil {
			return s.backendError(v.dto.SessionId, e)
		}
		for _, entry := range entries {
			if _, ok := out[entry.EntryId]; ok {
				return apicore.InternalError()
			}
			out[entry.EntryId] = entry
			if entry.Kind == "directory" {
				if e = walk(storage, entry.EntryId); e != nil {
					return e
				}
			}
		}
		return nil
	}
	for _, st := range storages {
		if e = walk(st.StorageId, ""); e != nil {
			return nil, e
		}
	}
	return out, nil
}
