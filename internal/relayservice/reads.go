package relayservice

import (
	"context"
	"sort"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

type cursor struct {
	subject, revision, registry, query string
	after                              int
	expires                            time.Time
}

func (s *Service) ListRelays(ctx context.Context, c application.Caller, q api.ListRelaysRequest) (api.RelayPage, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.RelayPage{}, apicore.InternalError()
	}
	defer snap.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	query := api.ListRelaysQuery{}
	if q.Query != nil {
		query = *q.Query
	}
	limit := 100
	if query.Limit != nil {
		limit = *query.Limit
	}
	if limit < 1 || limit > 200 || (query.Filter != nil && *query.Filter != "") || (query.Sort != nil && *query.Sort != "") {
		return api.RelayPage{}, apicore.InvalidRequest()
	}
	if query.SnapshotRevision != nil && *query.SnapshotRevision != snap.Revision() {
		return api.RelayPage{}, apicore.PreconditionFailed()
	}
	ids := make([]string, 0, len(s.relays))
	for id, r := range s.relays {
		if r.owner == subject(c) || r.value.PrimaryReceiverDeviceId == c.Principal.DeviceID {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	// Registry state, including generation, participates in the snapshot binding.
	values := make([]api.Relay, 0, len(ids))
	for _, id := range ids {
		v := s.relays[id].value
		v.Lease.Url = string(s.unseal(s.relays[id].url))
		values = append(values, v)
	}
	generations := make([]uint64, 0, len(ids))
	for _, id := range ids {
		generations = append(generations, s.relays[id].generation)
	}
	registry := stringHash([]any{values, generations})
	query.Cursor = nil
	// Bind the effective limit, not its representation: an omitted limit and
	// the explicit default are the same query and must hash alike, or a
	// resumed page is rejected as a different query.
	query.Limit = &limit
	queryHash := stringHash(query)
	principal := stringHash([]any{subject(c), c.Principal.Scopes})
	start := 0
	if q.Query != nil && q.Query.Cursor != nil {
		v, ok := s.cursors[*q.Query.Cursor]
		if !ok || v.subject != principal || v.revision != snap.Revision() || v.registry != registry || v.query != queryHash || !s.options.Clock().Before(v.expires) {
			return api.RelayPage{}, apicore.CursorExpired()
		}
		start = v.after
	}
	if start < 0 || start > len(values) {
		return api.RelayPage{}, apicore.CursorExpired()
	}
	end := min(start+limit, len(values))
	makeCursor := func(after int) (string, error) {
		token, e := s.token()
		if e != nil {
			return "", e
		}
		s.cursors[token] = cursor{principal, snap.Revision(), registry, queryHash, after, s.options.Clock().Add(15 * time.Minute)}
		return token, nil
	}
	token, e := makeCursor(start)
	if e != nil {
		return api.RelayPage{}, e
	}
	p := api.RelayPage{Items: append([]api.Relay{}, values[start:end]...), Revision: snap.Revision(), EventWatermark: "0", SnapshotCursor: token}
	// Read the latest change sequence from this same snapshot.
	after := ""
	for {
		entries, next := snap.ChangeLog(after, 200)
		for _, entry := range entries {
			p.EventWatermark = entry.Sequence
		}
		if next == "" {
			break
		}
		after = next
	}
	if snap.Err() != nil {
		return api.RelayPage{}, apicore.InternalError()
	}
	if end < len(values) {
		next, e := makeCursor(end)
		if e != nil {
			return api.RelayPage{}, e
		}
		p.NextCursor = &next
	}
	return p, nil
}
func stringHash(v any) string { h := fingerprint(v); return string(h[:]) }
