package jobs

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type cachedPage struct {
	Binding   string
	Revision  string
	Watermark string
	Expires   time.Time
	Offset    int
	Jobs      []apitypes.Job
	Items     []apitypes.JobItem
	Snapshot  string
}

func binding(p apicore.Principal, resource string, query any) string {
	raw, _ := json.Marshal(struct {
		Principal apicore.Principal
		Resource  string
		Query     any
	}{p, resource, query})
	return string(raw)
}
func pageLimit(limit *int) int {
	if limit != nil {
		return *limit
	}
	return 100
}
func (s *Service) cached(token, binding string) (cachedPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.pages {
		if !now.Before(v.Expires) {
			delete(s.pages, k)
		}
	}
	page, ok := s.pages[token]
	if !ok {
		return cachedPage{}, apicore.CursorExpired()
	}
	if page.Binding != binding {
		return cachedPage{}, apicore.InvalidRequest()
	}
	return page, nil
}
func (s *Service) cache(page cachedPage) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.pages {
		if !now.Before(v.Expires) {
			delete(s.pages, k)
		}
	}
	token := uuid.NewString()
	if page.Snapshot == "" {
		page.Snapshot = token
	}
	s.pages[token] = page
	return token
}
func (s *Service) List(ctx context.Context, p apicore.Principal, q apitypes.JobQuery) (apitypes.JobPage, error) {
	var out apitypes.JobPage
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if err := s.validate("JobQuery", q); err != nil {
		return out, err
	}
	if q.Filter != nil || q.Sort != nil {
		return out, apicore.InvalidRequest()
	}
	cursor := q.Cursor
	q.Cursor = nil
	key := binding(p, "jobs", q)
	var page cachedPage
	var err error
	if cursor != nil {
		page, err = s.cached(*cursor, key)
		if err != nil {
			return out, err
		}
		// Recheck current permissions even when serving a cached snapshot:
		// a job whose ownership or grants changed after the first page was
		// cached must not leak through its cursor.
		snap, e := s.repo.Snapshot(ctx)
		if e != nil {
			return out, e
		}
		defer snap.Close()
		visible := make([]apitypes.Job, 0, len(page.Jobs))
		for _, cachedJob := range page.Jobs {
			j, d, e := load(snap, cachedJob.JobId)
			if e != nil {
				continue
			}
			if authorised(p, j, d) {
				visible = append(visible, cachedJob)
			}
		}
		page.Jobs = visible
		if page.Offset > len(page.Jobs) {
			page.Offset = len(page.Jobs)
		}
	} else {
		snap, e := s.repo.Snapshot(ctx)
		if e != nil {
			return out, e
		}
		defer snap.Close()
		if q.SnapshotRevision != nil && *q.SnapshotRevision != snap.Revision() {
			return out, apicore.RevisionConflict()
		}
		page = cachedPage{Binding: key, Revision: snap.Revision(), Watermark: snap.Revision(), Expires: time.Now().Add(15 * time.Minute), Jobs: []apitypes.Job{}}
		after := ""
		for {
			entries, next := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
			for _, entry := range entries {
				j, d, e := load(snap, entry.ID)
				if e != nil {
					return out, e
				}
				if !authorised(p, j, d) {
					continue
				}
				if q.OperationId != nil && *q.OperationId != string(j.OperationId) {
					continue
				}
				if q.Status != nil && *q.Status != string(j.Status) {
					continue
				}
				page.Jobs = append(page.Jobs, j)
			}
			if next == "" {
				break
			}
			after = next
		}
		if err = snap.Err(); err != nil {
			return out, err
		}
		page.Snapshot = s.cache(page)
	}
	end := page.Offset + pageLimit(q.Limit)
	if end > len(page.Jobs) {
		end = len(page.Jobs)
	}
	out = apitypes.JobPage{Items: page.Jobs[page.Offset:end], Revision: page.Revision, SnapshotCursor: page.Snapshot, EventWatermark: page.Watermark}
	if end < len(page.Jobs) {
		page.Offset = end
		next := s.cache(page)
		out.NextCursor = &next
	}
	// Return an isolated copy so callers cannot mutate future cached pages.
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	out = apitypes.JobPage{}
	err = json.Unmarshal(raw, &out)
	return out, err
}
func (s *Service) ListJobItems(ctx context.Context, p apicore.Principal, id string, q apitypes.JobItemQuery) (apitypes.JobItemPage, error) {
	var out apitypes.JobItemPage
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if err := s.validate("JobItemQuery", q); err != nil {
		return out, err
	}
	if q.Filter != nil || q.Sort != nil {
		return out, apicore.InvalidRequest()
	}
	// Recheck current permissions even when serving a cached snapshot.
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return out, err
	}
	defer snap.Close()
	j, d, err := load(snap, id)
	if err != nil {
		return out, err
	}
	if !authorised(p, j, d) {
		return out, apicore.NotFound()
	}
	cursor := q.Cursor
	if cursor != nil && *cursor == id {
		cursor = nil
	}
	q.Cursor = nil
	key := binding(p, "jobs/"+id+"/items", q)
	var page cachedPage
	if cursor != nil {
		page, err = s.cached(*cursor, key)
		if err != nil {
			return out, err
		}
	} else {
		if q.SnapshotRevision != nil && *q.SnapshotRevision != j.Revision {
			return out, apicore.RevisionConflict()
		}
		items, e := readItems(snap, id, d)
		if e != nil {
			return out, e
		}
		page = cachedPage{Binding: key, Revision: j.Revision, Watermark: snap.Revision(), Expires: time.Now().Add(15 * time.Minute), Items: items}
		page.Snapshot = s.cache(page)
	}
	end := page.Offset + pageLimit(q.Limit)
	if end > len(page.Items) {
		end = len(page.Items)
	}
	out = apitypes.JobItemPage{Items: page.Items[page.Offset:end], Revision: page.Revision, SnapshotCursor: page.Snapshot, EventWatermark: page.Watermark}
	if end < len(page.Items) {
		page.Offset = end
		next := s.cache(page)
		out.NextCursor = &next
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	out = apitypes.JobItemPage{}
	err = json.Unmarshal(raw, &out)
	return out, err
}
