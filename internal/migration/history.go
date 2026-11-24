package migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type eventRecord struct {
	raw          map[string]any
	offset       int
	id, sequence string
}

func (p *planner) history(ctx context.Context) error {
	rawEvents := arrayValue(p.roots["sync-play-events"])
	records := make([]eventRecord, 0, len(rawEvents))
	byID := map[string][]int{}
	bySequence := map[string][]int{}
	for offset, value := range rawEvents {
		event, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid play event at %d", offset)
		}
		id := textValue(event["eventId"])
		if id == "" {
			id = p.id("observation", fmt.Sprintf("sync-play-events:%d", offset))
		}
		sequence, ok := unsigned(event["deviceSequence"])
		seqKey := ""
		if ok && sequence > 0 && textValue(event["deviceId"]) != "" {
			seqKey = textValue(event["deviceId"]) + ":" + strconv.FormatUint(sequence, 10)
		}
		record := eventRecord{event, offset, id, seqKey}
		records = append(records, record)
		index := len(records) - 1
		byID[id] = append(byID[id], index)
		if seqKey != "" {
			bySequence[seqKey] = append(bySequence[seqKey], index)
		}
	}
	conflicted := map[int]bool{}
	for _, groups := range []map[string][]int{byID, bySequence} {
		for _, indices := range groups {
			first := encode(records[indices[0]].raw)
			for _, i := range indices[1:] {
				if !bytes.Equal(first, encode(records[i].raw)) {
					for _, j := range indices {
						conflicted[j] = true
					}
					break
				}
			}
		}
	}
	counted := map[string]uint64{}
	// The old app attributes a play by the match key of a local library song (the
	// last song in library order wins a shared key) before it tries the track id
	// (server/app_sync_auto.go:509-528). Counted plays follow that rule, so the
	// migrated count equals the number the old app displayed.
	localMatch := map[string]string{}
	for _, trackID := range p.trackOrder {
		song := p.songs[trackID]
		if textValue(song["syncSourceDeviceId"]) != "" || textValue(song["path"]) == "" {
			continue
		}
		localMatch[legacyMatchKey(song)] = trackID
	}
	seenID := map[string]bool{}
	seenSequence := map[string]bool{}
	// Each accepted event may match at most one timestamp in a legacy count history.
	matches := map[string][][2]time.Time{}
	for index, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw := record.raw
		if conflicted[index] {
			p.unresolved("sync-play-events", record.offset, raw, "conflicting observation ID or origin sequence")
			p.issue("F44", "ambiguous", record.id, "conflicting event quarantined")
			continue
		}
		if seenID[record.id] || (record.sequence != "" && seenSequence[record.sequence]) {
			continue
		}
		seenID[record.id] = true
		if record.sequence != "" {
			seenSequence[record.sequence] = true
		}
		at, validTime := parseTime(raw["playedAt"])
		elapsed, validElapsed := unsigned(raw["durationPlayedMs"])
		seq, validSequence := unsigned(raw["deviceSequence"])
		device := p.deviceRef(textValue(raw["deviceId"]))
		completed, validCompleted := raw["completed"].(bool)
		id := ""
		if validCompleted && validElapsed && elapsed <= 9007199254740991 && (completed || elapsed >= 30000) {
			id = localMatch[textValue(raw["matchKey"])]
		}
		if id == "" {
			id = p.resolveEvent(raw)
		}
		if id == "" || !validTime || !validElapsed || elapsed > 9007199254740991 || !validSequence || device == "" || !validCompleted {
			reason := "unresolved track reference"
			if !validTime {
				reason = "invalid occurredAt"
			}
			if !validElapsed || elapsed > 9007199254740991 {
				reason = "unsafe elapsed milliseconds"
			}
			if !validSequence || device == "" {
				reason = "invalid origin or sequence"
			}
			if !validCompleted {
				reason = "invalid completed boolean"
			}
			p.unresolved("sync-play-events", record.offset, raw, reason)
			continue
		}
		observation := apitypes.PlayObservation{ObservationId: record.id, TrackId: id, OriginDeviceId: device, DeviceSequence: strconv.FormatUint(seq, 10), OccurredAt: at, ElapsedMilliseconds: int(elapsed), FinishReason: "unknown"}
		if completed {
			observation.FinishReason = "ended"
		}
		if session := textValue(raw["playbackSessionId"]); session != "" {
			observation.PlaybackSessionId = &session
		}
		contribution := apitypes.PlayHistoryEntryCountContribution("notCounted")
		if completed || elapsed >= 30000 {
			contribution = "counted"
			counted[id]++
		}
		p.add(storage.Observations, record.id, observation)
		p.result.Appends = append(p.result.Appends, repository.AppendRecord{Stream: storage.HistoryStream, Value: encode(apitypes.PlayHistoryEntry{Observation: observation, CountContribution: contribution})})
		receipt := apitypes.ObservationReceipt{ObservationId: record.id, AppliedAt: p.result.Migration.CompletedAt, Status: "applied"}
		countedAt, validCountedAt := parseTime(raw["countedAt"])
		if validCountedAt {
			receipt.LegacyCountedAt = &countedAt
		} else if raw["countedAt"] != nil && textValue(raw["countedAt"]) != "0001-01-01T00:00:00Z" {
			p.issue("F51", "invalid", raw["countedAt"], "invalid legacyCountedAt archived")
		}
		p.result.Receipts = append(p.result.Receipts, repository.Receipt{Key: "migration:observation:" + record.id, Response: encode(receipt)})
		if record.sequence != "" {
			p.result.Receipts = append(p.result.Receipts, repository.Receipt{Key: "migration:originSequence:" + record.sequence, Response: encode(receipt)})
		}
		if key := textValue(raw["matchKey"]); key != "" {
			p.add(storage.LegacyHistoryRefs, record.id, apitypes.LegacyHistoryReference{MatchKey: key})
		}
		if contribution == "counted" {
			matches[id] = append(matches[id], [2]time.Time{at, countedAt})
		}
	}
	legacy := p.root("playcounts")
	marker := p.root("playcounts-base-migration")
	baseMigrated, _ := marker["migrated"].(bool)
	if value, exists := marker["migrated"]; exists {
		if _, ok := value.(bool); !ok {
			p.issue("A06", "invalid", value, "invalid base migration marker; recompute base from cumulative count")
		}
	}
	if baseMigrated {
		if _, exists := p.roots["playcounts-base"]; !exists {
			return fmt.Errorf("legacy migrated marker requires playcounts-base root")
		}
		legacy = p.root("playcounts-base")
		p.issue("A06", "ambiguous", marker, "existing playcounts-base migration marker honoured; stored base not subtracted again")
	}
	for _, id := range p.trackOrder {
		track := p.tracks[id]
		song := p.songs[id]
		path := textValue(song["path"])
		// A path-keyed root counts only when the path identifies this track
		// uniquely. An ambiguous root is quarantined by the sweep below
		// instead of being applied in full to every track sharing the path.
		var raw any
		present := false
		if path != "" && len(unique(p.paths[path])) == 1 {
			raw, present = legacy[path]
		}
		if !present {
			raw, present = legacy[id]
		}
		if !present && path != "" && len(unique(p.paths[p.normalisePath(path)])) == 1 {
			raw, present = legacy[p.normalisePath(path)]
		}
		countMap := objectValue(raw)
		count := uint64(0)
		if present {
			if countMap == nil {
				return fmt.Errorf("invalid playcount for track %s", id)
			}
			var ok bool
			count, ok = unsigned(countMap["count"])
			if !ok {
				p.issue("F40", "invalid", countMap["count"], "legacy count=0")
			}
		}
		base := count
		if !baseMigrated {
			if base < counted[id] {
				p.issue("F40", "countUnderflow", map[string]any{"legacyCount": strconv.FormatUint(count, 10), "countedObservationCount": strconv.FormatUint(counted[id], 10)}, "base=0; retained counted observations")
				base = 0
			} else {
				base -= counted[id]
			}
		}
		total := base + counted[id]
		if total < base {
			return fmt.Errorf("play count exceeds uint64 for %s", id)
		}
		if !present {
			base = 0
			total = counted[id]
		}
		p.add(storage.LegacyCountBases, id, apitypes.LegacyCountBase{TrackId: id, Count: strconv.FormatUint(base, 10)})
		track.Statistics.PlayCount = strconv.FormatUint(total, 10)
		p.legacyHistory(id, path, countMap, matches[id], !baseMigrated)
		p.remoteCounts(id, song, counted[id], !present && textValue(song["syncSourceDeviceId"]) != "")
		if remote := objectValue(song["syncPlayCount"]); remote != nil {
			// A proven origin base may be projected when no local cumulative value
			// exists. An existing local count always takes priority.
			if !present && textValue(song["syncSourceDeviceId"]) != "" {
				remoteCount, ok := unsigned(remote["count"])
				if ok {
					remoteBase := uint64(0)
					if remoteCount >= counted[id] {
						remoteBase = remoteCount - counted[id]
					} else {
						p.issue("F58", "countUnderflow", remote["count"], "remote origin base=0")
					}
					track.Statistics.PlayCount = strconv.FormatUint(remoteBase+counted[id], 10)
				}
			}
		}
		p.add(storage.TrackStatistics, id, track.Statistics)
		p.add(storage.Tracks, id, *track)
	}
	// Never lose count roots that no longer resolve to a unique registered track.
	for _, key := range sortedKeys(legacy) {
		ids := unique(p.paths[key])
		if _, ok := p.tracks[key]; ok {
			ids = []string{key}
		}
		if len(ids) != 1 {
			p.unresolved("playcounts", 0, map[string]any{"trackId": key, "count": legacy[key]}, "count root has no unique track")
		}
	}
	return nil
}
func (p *planner) resolveEvent(raw map[string]any) string {
	id := textValue(raw["trackId"])
	if _, exists := p.tracks[id]; exists {
		return id
	}
	// The old event writer used the path as trackId when a song had no ID.
	// Repair only that documented fallback, requiring a unique source record.
	var aliases []string
	for _, trackID := range unique(p.paths[id]) {
		if textValue(p.songs[trackID]["id"]) == "" {
			aliases = append(aliases, trackID)
		}
	}
	if len(aliases) == 1 {
		p.result.IDMappings["legacyTrackId:"+id] = aliases[0]
		return aliases[0]
	}
	if len(aliases) > 1 {
		return ""
	}
	// Legacy event IDs sometimes name an origin track. Only explicit, unique
	// provenance links can repair that reference; title/hash equality cannot.
	var candidates []string
	for _, trackID := range p.trackOrder {
		song := p.songs[trackID]
		if textValue(song["syncSourceTrackId"]) == id && id != "" {
			candidates = append(candidates, trackID)
		}
	}
	candidates = unique(candidates)
	if len(candidates) == 1 {
		return candidates[0]
	}
	if len(candidates) > 1 {
		return ""
	}
	matches := unique(p.matches[textValue(raw["matchKey"])])
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}
func (p *planner) unresolved(store string, offset int, raw map[string]any, reason string) {
	id := p.id("unresolved", fmt.Sprintf("%s:%d:%s", store, offset, string(encode(raw))))
	p.add(storage.UnresolvedHistory, id, apitypes.UnresolvedHistoryRecord{SourceStore: store, SourceOffset: strconv.Itoa(offset), RawTrackId: textValue(raw["trackId"]), MatchKey: textValue(raw["matchKey"]), RawEvent: string(encode(raw)), Reason: reason})
	field := "F45"
	if reason == "invalid occurredAt" {
		field = "F50"
	}
	if reason == "unsafe elapsed milliseconds" {
		field = "F52"
	}
	p.issue(field, "ambiguous", nil, "history quarantined: "+reason)
}
func (p *planner) legacyHistory(trackID, path string, raw map[string]any, eventTimes [][2]time.Time, excludeMatches bool) {
	history, exists := raw["history"]
	if !exists {
		return
	}
	times, ok := history.([]any)
	if !ok {
		p.issue("F41", "invalid", history, "legacy history archived; expected array")
		return
	}
	consumed := make([]bool, len(eventTimes))
	for offset, value := range times {
		at, ok := parseTime(value)
		if !ok {
			p.unresolved("playcounts.history", offset, map[string]any{"trackId": trackID, "path": path, "time": value}, "invalid legacy history timestamp")
			continue
		}
		id := p.id("legacyHistory", fmt.Sprintf("%s:%d", trackID, offset))
		p.add(storage.LegacyHistory, id, apitypes.LegacyHistoryEntry{TrackId: trackID, OccurredAt: at})
		matched := false
		if excludeMatches {
			for i, pair := range eventTimes {
				if !consumed[i] && (at.Equal(pair[0]) || at.Equal(pair[1])) {
					consumed[i] = true
					matched = true
					break
				}
			}
		}
		if matched {
			continue
		}
		observation := apitypes.PlayObservation{ObservationId: id, TrackId: trackID, OriginDeviceId: p.localDevice, DeviceSequence: "0", OccurredAt: at, ElapsedMilliseconds: 0, FinishReason: "unknown"}
		p.result.Appends = append(p.result.Appends, repository.AppendRecord{Stream: storage.HistoryStream, Value: encode(apitypes.PlayHistoryEntry{Observation: observation, CountContribution: "baseCovered"})})
	}
}
func (p *planner) remoteCounts(trackID string, song map[string]any, counted uint64, project bool) {
	raw := objectValue(song["syncPlayCount"])
	if raw == nil {
		if value, exists := song["syncPlayCount"]; exists && value != nil {
			p.issue("F32", "invalid", value, "remote count snapshot unknown; local statistics retained")
		}
		return
	}
	origin := p.remoteOrigin(song)
	if origin == "" {
		p.issue("F58", "ambiguous", nil, "remote display snapshot isolated; unknown origin; never added to local count")
		p.unresolved("syncPlayCount", 0, map[string]any{"trackId": trackID, "snapshot": raw}, "remote cumulative snapshot has unknown origin")
		return
	}
	count, ok := unsigned(raw["count"])
	if !ok {
		p.issue("F58", "invalid", raw["count"], "remote count quarantined")
		return
	}
	snapshotHash := sha256.Sum256(encode(raw))
	id := origin + ":" + trackID + ":" + hex.EncodeToString(snapshotHash[:16])
	if p.remoteSnapshots == nil {
		p.remoteSnapshots = map[string]bool{}
	}
	if p.remoteSnapshots[id] {
		return
	}
	p.remoteSnapshots[id] = true
	base := count
	if project {
		if count >= counted {
			base = count - counted
		} else {
			base = 0
		}
	}
	p.add(storage.LegacyOriginCountBases, id, apitypes.LegacyOriginCountBase{OriginDeviceId: origin, Count: strconv.FormatUint(base, 10)})
	if value, exists := raw["history"]; exists {
		if _, ok := value.([]any); !ok {
			p.issue("F59", "invalid", value, "remote history archived; expected array")
		}
	}
	for offset, value := range arrayValue(raw["history"]) {
		at, ok := parseTime(value)
		if !ok {
			p.unresolved("syncPlayCount.history", offset, map[string]any{"trackId": trackID, "originDeviceId": origin, "time": value}, "invalid remote history timestamp")
			continue
		}
		contribution := apitypes.PlayHistoryEntryCountContribution("unresolved")
		if project {
			contribution = "baseCovered"
		}
		observation := apitypes.PlayObservation{ObservationId: p.id("originHistory", fmt.Sprintf("%s:%d", id, offset)), TrackId: trackID, OriginDeviceId: origin, DeviceSequence: "0", OccurredAt: at, ElapsedMilliseconds: 0, FinishReason: "unknown"}
		p.result.Appends = append(p.result.Appends, repository.AppendRecord{Stream: storage.HistoryStream, Value: encode(apitypes.PlayHistoryEntry{Observation: observation, CountContribution: contribution})})
		p.add(storage.LegacyOriginHistory, fmt.Sprintf("%s:%d", id, offset), apitypes.LegacyOriginHistoryEntry{OriginDeviceId: origin, Occurrence: strconv.Itoa(offset), OccurredAt: at})
	}
}
