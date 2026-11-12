package playback

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strconv"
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
	SnapshotRevision *string `json:"snapshotRevision"`
	Filter           *string `json:"filter"`
	Sort             *string `json:"sort"`
}
type pageCursor struct {
	Resource, Revision, Subject, After string
	Issued                             int64
}

func query(v any) pageQuery { var p pageQuery; _ = json.Unmarshal(bytes(v), &p); return p }
func subject(caller application.Caller) string {
	scopes := []string{}
	for k := range caller.Principal.Scopes {
		scopes = append(scopes, k)
	}
	sort.Strings(scopes)
	return string(bytes([]any{caller.Principal.Kind, caller.Principal.DeviceID, caller.Principal.CredentialGeneration, scopes}))
}
func (c *Core) cursor(caller application.Caller, resource, revision, after string) string {
	raw := bytes(pageCursor{resource, revision, subject(caller), after, c.options.Clock().Unix()})
	m := hmac.New(sha256.New, c.cursorKey)
	_, _ = m.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func (c *Core) pageRef(caller application.Caller, resource, revision string) api.PageRef {
	return api.PageRef{Resource: resource, SnapshotRevision: revision, Cursor: c.cursor(caller, resource, revision, "")}
}
func (c *Core) page(caller application.Caller, resource, revision string, p pageQuery) (string, int, error) {
	limit := 100
	if p.Limit != nil {
		limit = *p.Limit
	}
	if limit < 1 || limit > 200 {
		return "", 0, apicore.InvalidRequest()
	}
	if p.Filter != nil && *p.Filter != "" || p.Sort != nil && *p.Sort != "" {
		return "", 0, apicore.InvalidRequest()
	}
	if p.SnapshotRevision != nil && *p.SnapshotRevision != revision {
		return "", 0, precondition(revision, "snapshot_changed")
	}
	if p.Cursor == nil {
		return "", limit, nil
	}
	if len(*p.Cursor) > 8192 {
		return "", 0, apicore.CursorExpired()
	}
	parts := strings.Split(*p.Cursor, ".")
	if len(parts) != 2 {
		return "", 0, apicore.CursorExpired()
	}
	raw, e1 := base64.RawURLEncoding.DecodeString(parts[0])
	sig, e2 := base64.RawURLEncoding.DecodeString(parts[1])
	m := hmac.New(sha256.New, c.cursorKey)
	_, _ = m.Write(raw)
	var v pageCursor
	if e1 != nil || e2 != nil || !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(raw, &v) != nil || v.Resource != resource || v.Subject != subject(caller) || v.Revision != revision || c.options.Clock().Sub(time.Unix(v.Issued, 0)) > 15*time.Minute {
		return "", 0, apicore.CursorExpired()
	}
	return v.After, limit, nil
}
func (c *Core) GetPlaybackSession(ctx context.Context, caller application.Caller, r api.GetPlaybackSessionRequest) (api.PlaybackSession, error) {
	if err := scope(caller, "playback.read"); err != nil {
		return api.PlaybackSession{}, err
	}
	m := c.memory(r.Path.Id)
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PlaybackSession{}, err
	}
	defer s.Close()
	v, ok, err := read[api.PlaybackSession](s, storage.PlaybackSessions, r.Path.Id)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, apicore.NotFound()
	}
	return c.engineProjection(caller, v), nil
}
func (c *Core) ListPlaybackSessions(ctx context.Context, caller application.Caller, r api.ListPlaybackSessionsRequest) (api.PlaybackSessionPage, error) {
	if err := scope(caller, "playback.read"); err != nil {
		return api.PlaybackSessionPage{}, err
	}
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PlaybackSessionPage{}, err
	}
	defer s.Close()
	resource := "sessions"
	host := r.Query != nil && r.Query.Target != nil
	if host {
		if *r.Query.Target != "host" {
			return api.PlaybackSessionPage{}, apicore.InvalidRequest()
		}
		resource += "/host"
	}
	after, limit, err := c.page(caller, resource, s.Revision(), query(r.Query))
	if err != nil {
		return api.PlaybackSessionPage{}, err
	}
	sessions, err := all[api.PlaybackSession](s, storage.PlaybackSessions)
	if err != nil {
		return api.PlaybackSessionPage{}, err
	}
	filtered := []api.PlaybackSession{}
	for _, v := range sessions {
		if v.SessionId > after && (!host || v.TargetDeviceId == c.options.HostDeviceID && v.State == "open") {
			filtered = append(filtered, v)
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].SessionId < filtered[j].SessionId })
	end := min(limit, len(filtered))
	p := api.PlaybackSessionPage{Items: []api.PlaybackSession{}, Revision: s.Revision(), EventWatermark: "0", SnapshotCursor: c.cursor(caller, resource, s.Revision(), after)}
	for _, v := range filtered[:end] {
		p.Items = append(p.Items, c.engineProjection(caller, v))
	}
	if end < len(filtered) {
		p.NextCursor = ptr(c.cursor(caller, resource, s.Revision(), filtered[end-1].SessionId))
	}
	return p, s.Err()
}
func (c *Core) GetQueue(ctx context.Context, caller application.Caller, r api.GetQueueRequest) (api.QueueEntryPage, error) {
	if err := scope(caller, "playback.read"); err != nil {
		return api.QueueEntryPage{}, err
	}
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.QueueEntryPage{}, err
	}
	defer s.Close()
	q, ok, err := read[api.PlaybackQueueRecord](s, storage.PlaybackQueues, r.Path.Id)
	if err != nil {
		return api.QueueEntryPage{}, err
	}
	if !ok {
		return api.QueueEntryPage{}, apicore.NotFound()
	}
	resource := "queue/" + r.Path.Id
	order := "original"
	if r.Query != nil && r.Query.Order != nil {
		order = string(*r.Query.Order)
	}
	if order != "original" && order != "play" {
		return api.QueueEntryPage{}, apicore.InvalidRequest()
	}
	if order == "play" {
		resource += "/play"
	}
	positions := map[string]int{}
	for i, id := range q.PlayOrder {
		positions[id] = i
	}
	for i := range q.Entries {
		q.Entries[i].PlayPosition = positions[q.Entries[i].EntryId]
	}
	if order == "play" {
		sort.Slice(q.Entries, func(i, j int) bool { return q.Entries[i].PlayPosition < q.Entries[j].PlayPosition })
	}
	after, limit, err := c.page(caller, resource, q.QueueRevision, query(r.Query))
	if err != nil {
		return api.QueueEntryPage{}, err
	}
	start := int(number(after))
	if start < 0 || start > len(q.Entries) {
		return api.QueueEntryPage{}, apicore.CursorExpired()
	}
	end := min(start+limit, len(q.Entries))
	p := api.QueueEntryPage{Items: append([]api.QueueEntry{}, q.Entries[start:end]...), QueueRevision: q.QueueRevision, Revision: q.QueueRevision, EventWatermark: "0", SnapshotCursor: c.cursor(caller, resource, q.QueueRevision, after)}
	if end < len(q.Entries) {
		p.NextCursor = ptr(c.cursor(caller, resource, q.QueueRevision, formatInt(end)))
	}
	return p, nil
}
func formatInt(v int) string { return strconv.Itoa(v) }
func (c *Core) ListPlaybackDirectives(ctx context.Context, caller application.Caller, r api.ListPlaybackDirectivesRequest) (api.PlaybackDirectivePage, error) {
	if err := scope(caller, "receiver.report"); err != nil {
		return api.PlaybackDirectivePage{}, err
	}
	m := c.memory(r.Path.Id)
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PlaybackDirectivePage{}, err
	}
	defer s.Close()
	session, ok, err := read[api.PlaybackSession](s, storage.PlaybackSessions, r.Path.Id)
	if err != nil {
		return api.PlaybackDirectivePage{}, err
	}
	if !ok {
		return api.PlaybackDirectivePage{}, apicore.NotFound()
	}
	if !c.owns(caller, session.TargetDeviceId) {
		return api.PlaybackDirectivePage{}, apicore.PermissionDenied()
	}
	resource := "directives/" + r.Path.Id
	after, limit, err := c.page(caller, resource, session.Revision, query(r.Query))
	if err != nil {
		return api.PlaybackDirectivePage{}, err
	}
	start := int(number(after))
	if start < 0 || start > len(m.pending) {
		return api.PlaybackDirectivePage{}, apicore.CursorExpired()
	}
	end := min(start+limit, len(m.pending))
	p := api.PlaybackDirectivePage{Items: append([]api.PlaybackDirective{}, m.pending[start:end]...), Revision: session.Revision, EventWatermark: "0", SnapshotCursor: c.cursor(caller, resource, session.Revision, after)}
	if end < len(m.pending) {
		p.NextCursor = ptr(c.cursor(caller, resource, session.Revision, formatInt(end)))
	}
	return p, nil
}
func (c *Core) outputs(s repository.Snapshot) ([]api.Output, error) {
	availability := api.OutputAvailability("unavailable")
	if c.options.HostOutputAvailable != nil && c.options.HostOutputAvailable() {
		availability = "available"
	}
	outputs := []api.Output{{OutputId: "hostAudio", TargetDeviceId: c.options.HostDeviceID, DisplayName: "Host audio", Kind: "hostAudio", IsDefault: true, Availability: availability, Capabilities: []string{"playback"}}}
	for _, name := range c.hostDeviceNamesSnapshot() {
		outputs = append(outputs, api.Output{OutputId: api.OutputId(hostDeviceOutputPrefix + name), TargetDeviceId: c.options.HostDeviceID, DisplayName: name, Kind: "hostDevice", IsDefault: false, Availability: availability, Capabilities: []string{"playback"}})
	}
	as, err := all[api.EngineAttachmentRecord](s, storage.EngineAttachments)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, a := range as {
		if a.State == "detached" || a.TargetDeviceId == c.options.HostDeviceID || seen[a.TargetDeviceId] {
			continue
		}
		seen[a.TargetDeviceId] = true
		outputs = append(outputs, api.Output{OutputId: "receiver/" + a.TargetDeviceId, TargetDeviceId: a.TargetDeviceId, DisplayName: a.TargetDeviceId, Kind: "receiver", Availability: "available", Capabilities: []string{"playback"}})
	}
	sort.Slice(outputs, func(i, j int) bool { return outputs[i].OutputId < outputs[j].OutputId })
	return outputs, nil
}
func (c *Core) ListOutputs(ctx context.Context, caller application.Caller, r api.ListOutputsRequest) (api.OutputPage, error) {
	if err := scope(caller, "playback.read"); err != nil {
		return api.OutputPage{}, err
	}
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.OutputPage{}, err
	}
	defer s.Close()
	after, limit, err := c.page(caller, "outputs", s.Revision(), query(r.Query))
	if err != nil {
		return api.OutputPage{}, err
	}
	outputs, err := c.outputs(s)
	if err != nil {
		return api.OutputPage{}, err
	}
	start := 0
	for start < len(outputs) && outputs[start].OutputId <= after {
		start++
	}
	end := min(start+limit, len(outputs))
	p := api.OutputPage{Items: outputs[start:end], Revision: s.Revision(), EventWatermark: "0", SnapshotCursor: c.cursor(caller, "outputs", s.Revision(), after)}
	if end < len(outputs) {
		p.NextCursor = ptr(c.cursor(caller, "outputs", s.Revision(), outputs[end-1].OutputId))
	}
	return p, nil
}
func (c *Core) ListPlayHistory(ctx context.Context, caller application.Caller, r api.ListPlayHistoryRequest) (api.PlayHistoryPage, error) {
	if err := scope(caller, "library.read"); err != nil {
		return api.PlayHistoryPage{}, err
	}
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PlayHistoryPage{}, err
	}
	defer s.Close()
	after, limit, err := c.page(caller, "history", s.Revision(), query(r.Query))
	if err != nil {
		return api.PlayHistoryPage{}, err
	}
	es, next := s.ScanStream(storage.HistoryStream, after, limit)
	p := api.PlayHistoryPage{Items: []api.PlayHistoryEntry{}, Revision: s.Revision(), EventWatermark: "0", SnapshotCursor: c.cursor(caller, "history", s.Revision(), after)}
	for _, e := range es {
		var v api.PlayHistoryEntry
		if err = json.Unmarshal(e.Value, &v); err != nil {
			return p, err
		}
		p.Items = append(p.Items, v)
	}
	if next != "" {
		p.NextCursor = ptr(c.cursor(caller, "history", s.Revision(), next))
	}
	return p, s.Err()
}
