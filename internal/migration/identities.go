package migration

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

func (p *planner) library(ctx context.Context) error {
	for i, item := range arrayValue(p.roots["library"]) {
		song, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("legacy library entry %d must be an object", i)
		}
		if err := p.track(ctx, song, fmt.Sprintf("library:%d", i)); err != nil {
			return err
		}
	}
	// The legacy app hid a remote catalogue track whose match key equals a local
	// library song, and kept only the first remote track per key. The first local
	// track in library order wins a shared key.
	localKeys := map[string]string{}
	localByParts := map[string][]string{}
	for _, id := range p.trackOrder {
		key := legacyMatchKey(p.songs[id])
		if _, exists := localKeys[key]; !exists {
			localKeys[key] = id
		}
		parts := legacyMatchParts(p.songs[id])
		localByParts[parts] = append(localByParts[parts], id)
	}
	remoteKeys := map[string]string{}
	for _, deviceID := range sortedKeys(p.root("sync-remote-catalog")) {
		catalog, ok := p.root("sync-remote-catalog")[deviceID].(map[string]any)
		if !ok {
			return fmt.Errorf("invalid remote catalog %s", deviceID)
		}
		tracks, ok := catalog["tracks"].([]any)
		if !ok {
			return fmt.Errorf("invalid remote catalog tracks %s", deviceID)
		}
		origin := p.deviceRef(deviceID)
		if origin == "" {
			p.issue("A04a", "invalid", deviceID, "remote catalogue of an empty or all-zero device skipped; original archived in backup")
			continue
		}
		for i, value := range tracks {
			raw, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("invalid remote track %s:%d", deviceID, i)
			}
			song := make(map[string]any, len(raw)+3)
			for k, v := range raw {
				song[k] = v
			}
			song["syncSourceDeviceId"] = deviceID
			song["syncSourceTrackId"] = textValue(raw["id"])
			song["syncSourcePeerName"] = textValue(catalog["displayName"])
			// Only explicit replica provenance can link a remote identity to a local one.
			replicaKey := origin + "\x00" + textValue(raw["id"])
			if ids := p.replicas[replicaKey]; len(ids) == 1 {
				p.remoteCounts(ids[0], song, 0, false)
				continue
			}
			// The legacy rule matches on the path base name for untitled songs, so the
			// key is computed before the path is removed.
			key := legacyMatchKey(song)
			if id, ok := localKeys[key]; ok {
				p.remoteCounts(id, song, 0, false)
				continue
			}
			if id, ok := remoteKeys[key]; ok {
				p.remoteCounts(id, song, 0, false)
				continue
			}
			// An unknown duration (0) cannot take part in the exact key, so it is
			// matched on the remaining parts. Only a single local candidate merges;
			// several candidates stay separate and are recorded as ambiguous.
			if d, _ := number(song["duration"]); d == 0 {
				candidates := localByParts[legacyMatchParts(song)]
				if len(candidates) == 1 {
					p.remoteCounts(candidates[0], song, 0, false)
					continue
				}
				if len(candidates) > 1 {
					p.issue("sync-remote-catalog", "ambiguous", textValue(raw["id"]), "duration unknown; several local tracks share title, artist and album; kept as remote replica")
				}
			}
			delete(song, "path")
			before := len(p.trackOrder)
			if err := p.track(ctx, song, fmt.Sprintf("sync-remote-catalog:%s:%d", deviceID, i)); err != nil {
				return err
			}
			if len(p.trackOrder) > before {
				remoteKeys[key] = p.trackOrder[before]
			}
		}
	}
	albums := map[string][]string{}
	titles := map[string]string{}
	credits := map[string][]apitypes.ArtistCredit{}
	for _, id := range p.trackOrder {
		song := p.songs[id]
		key := strings.ToLower(strings.TrimSpace(textValue(song["album"])))
		if key == "" {
			continue
		}
		albums[key] = append(albums[key], id)
		if _, exists := titles[key]; !exists {
			titles[key] = textValue(song["album"])
			credits[key] = p.artistCredits(textValue(song["albumartist"]))
		} else if textValue(song["albumartist"]) != p.songs[albums[key][0]]["albumartist"] {
			p.issue("F05", "ambiguous", song["album"], "legacy album grouping retained; differing album artist credits archived")
		}
	}
	claimedAlbumIDs := map[string]bool{}
	for _, key := range sortedKeys(albums) {
		ids := albums[key]
		albumID := p.id("album", key)
		// Preserve an explicitly stored ID only if all members agree on it and
		// no other album group has claimed it. Disagreement or a collision
		// keeps the generated ID, so distinct legacy albums are never merged
		// under one stored ID and no member's ID is silently dropped.
		storedID := ""
		agree := true
		for _, id := range ids {
			stored := textValue(p.songs[id]["albumId"])
			if stored == "" {
				continue
			}
			if storedID == "" {
				storedID = stored
			} else if stored != storedID {
				agree = false
			}
		}
		if storedID != "" && agree && !claimedAlbumIDs[storedID] {
			albumID = storedID
			claimedAlbumIDs[storedID] = true
		} else if storedID != "" {
			p.issue("F05", "ambiguous", storedID, "stored album IDs disagree or collide across albums; generated album ID retained")
		}
		p.albumKeys[key] = albumID
		p.result.IDMappings["album:"+key] = albumID
		sort.SliceStable(ids, func(i, j int) bool {
			a, b := p.songs[ids[i]], p.songs[ids[j]]
			ac, aok := number(a["customOrder"])
			bc, bok := number(b["customOrder"])
			if aok && bok {
				return ac < bc
			}
			if aok != bok {
				return aok
			}
			for _, field := range []string{"discNumber", "trackNumber"} {
				av, aok := unsigned(a[field])
				bv, bok := unsigned(b[field])
				if aok && bok && av != bv {
					return av < bv
				}
				if aok != bok {
					return aok
				}
			}
			return false
		})
		p.add(storage.Albums, albumID, apitypes.Album{Id: albumID, Title: titles[key], Artists: credits[key], Revision: "0", TrackCount: len(ids), TrackOrder: ids, TracksPageRef: page("albums/" + albumID + "/tracks")})
		for _, id := range ids {
			p.tracks[id].AlbumId = pointer(albumID)
		}
	}
	// Track statistics are added after all observations have been deduplicated.
	return nil
}
func (p *planner) artistCredits(text string) []apitypes.ArtistCredit {
	if text == "" {
		return []apitypes.ArtistCredit{}
	}
	key := "artist:" + text
	id, exists := p.result.IDMappings[key]
	if !exists {
		id = p.id("artist", text)
		p.add(storage.Artists, id, apitypes.Artist{Id: id, Name: text, Revision: "0", AlbumsPageRef: page("artists/" + id + "/albums"), TracksPageRef: page("artists/" + id + "/tracks")})
	}
	return []apitypes.ArtistCredit{{ArtistId: id, Name: text}}
}
func (p *planner) track(ctx context.Context, song map[string]any, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, exists := song["hubUrl"]; exists {
		p.issue("F25", "removed", nil, "unofficial provider endpoint removed; original only in backup")
	}
	if artwork := objectValue(song["syncArtwork"]); artwork != nil {
		if _, exists := artwork["endpoint"]; exists {
			p.issue("F55", "removed", nil, "legacy artwork endpoint removed; resolve verified assets")
		}
		if value, exists := artwork["available"]; exists {
			if _, ok := value.(bool); !ok {
				p.issue("F54", "invalid", value, "remote artwork availability unknown")
			}
		}
	} else if value, exists := song["syncArtwork"]; exists && value != nil {
		p.issue("F31", "invalid", value, "remote artwork advertisement unknown")
	}
	if value, exists := song["customOrder"]; exists {
		if _, ok := number(value); !ok {
			p.issue("F26", "invalid", value, "invalid custom order; use disc, track and source order")
		}
	}
	p.legacyText(song, "album", "F05")
	kind := textValue(song["type"])
	if kind == "" {
		if _, exists := song["type"]; !exists {
			kind = "file"
		}
	}
	// The legacy renderer names local files "local"; they are file sources.
	if kind == "local" {
		kind = "file"
	}
	if kind != "file" && kind != "youtube" {
		p.issue("F22", "invalid", song["type"], "track quarantined; no source kind inferred")
		return nil
	}
	id := textValue(song["id"])
	if id == "" {
		id = p.id("track", key)
		p.issue("F01", "missing", nil, "missing track ID repaired deterministically")
	}
	if _, exists := p.tracks[id]; exists {
		p.issue("F01", "ambiguous", id, "duplicate track ID quarantined; independent tracks not merged")
		return nil
	}
	p.result.IDMappings["track:"+key] = id
	track := &apitypes.Track{Id: id, Title: p.legacyText(song, "title", "F03"), Revision: "0", Artists: p.artistCredits(p.legacyText(song, "artist", "F04")), Statistics: apitypes.TrackStatistics{PlayCount: "0"}, Availability: apitypes.TrackAvailability{State: "unavailable", RemoteDeviceIds: []string{}, Revision: "0"}}
	meta := apitypes.TrackMetadata{ArtistText: textValue(song["artist"]), AlbumArtistText: p.legacyText(song, "albumartist", "F06"), GenreText: p.legacyText(song, "genre", "F13"), ComposerText: p.legacyText(song, "composer", "F14"), Genres: []string{}, Composers: []apitypes.Credit{}}
	if meta.GenreText != "" {
		meta.Genres = []string{meta.GenreText}
	}
	if meta.ComposerText != "" {
		meta.Composers = []apitypes.Credit{{Name: meta.ComposerText}}
	}
	if v, exists := song["year"]; exists {
		year, ok := unsigned(v)
		if ok && year >= 1 && year <= 9999 {
			meta.ReleaseDate = &apitypes.PartialDate{Precision: "year", Year: int(year)}
		} else {
			p.issue("F07", "invalid", v, "releaseDate unknown; original year archived")
		}
	}
	meta.TrackTotal = p.positive(song["trackTotal"], "F08")
	meta.DiscTotal = p.positive(song["discTotal"], "F09")
	meta.TrackNumber = p.positive(song["trackNumber"], "F10")
	meta.DiscNumber = p.positive(song["discNumber"], "F11")
	if meta.TrackNumber != nil && meta.TrackTotal != nil && *meta.TrackNumber > *meta.TrackTotal {
		p.issue("F10", "invalid", song["trackNumber"], "number retained; exceeds trackTotal and needs repair")
	}
	if meta.DiscNumber != nil && meta.DiscTotal != nil && *meta.DiscNumber > *meta.DiscTotal {
		p.issue("F11", "invalid", song["discNumber"], "number retained; exceeds discTotal and needs repair")
	}
	if value, exists := song["duration"]; exists {
		n, ok := number(value)
		if ok && n >= 0 {
			track.DurationSeconds = pointer(n)
		} else {
			p.issue("F12", "invalid", value, "duration unknown")
		}
	}
	formatLabel := p.legacyText(song, "fileType", "F15")
	format := strings.TrimPrefix(strings.ToLower(formatLabel), ".")
	if format == "wave" {
		format = "wav"
	}
	tech := apitypes.OriginalTechnicalMetadata{Format: apitypes.OriginalTechnicalMetadataFormat(format), FormatLabel: formatLabel}
	if !tech.Format.Valid() {
		tech.Format = "unknown"
		if formatLabel != "" {
			p.issue("F15", "invalid", song["fileType"], "format=unknown; formatLabel retained")
		}
	}
	if value, exists := song["fileSize"]; exists {
		if size, ok := unsigned(value); ok {
			tech.ByteSize = pointer(strconv.FormatUint(size, 10))
		} else {
			p.issue("F16", "invalid", value, "byteSize unknown")
		}
	}
	tech.SampleRateHz = p.positive(song["sampleRate"], "F17")
	if format == "flac" || format == "wav" || format == "aiff" || format == "alac" {
		tech.BitDepth = p.positive(song["bitDepth"], "F18")
	} else if v, exists := song["bitDepth"]; exists {
		if n, ok := unsigned(v); !ok || n != 0 {
			p.issue("F18", "invalid", v, "non-PCM bitDepth unknown")
		}
	}
	meta.OriginalTechnicalMetadata = tech
	track.Metadata = meta
	if kind == "file" {
		_ = track.Source.FromFileTrackSource(apitypes.FileTrackSource{Kind: "file"})
		if path := p.legacyText(song, "path", "F02"); path != "" {
			normal := p.normalisePath(path)
			p.add(storage.FileLocators, id, apitypes.FileLocator{Path: normal})
			p.paths[path] = append(p.paths[path], id)
			p.paths[normal] = append(p.paths[normal], id)
			info, err := os.Stat(normal)
			if err == nil && info.Mode().IsRegular() {
				track.Availability.LocalAudio = true
				track.Availability.Playable = true
				track.Availability.State = "local"
			} else {
				p.issue("F02", "missing", path, "locator retained; local audio unavailable")
			}
		}
		if source := p.legacyText(song, "sourceURL", "F23"); source != "" {
			p.add(storage.FileProvenance, id, apitypes.FileProvenance{SourceUrl: source})
		}
	} else {
		videoID, canonical, ok := youtubeURL(textValue(song["sourceURL"]))
		if !ok {
			p.issue("F23", "invalid", song["sourceURL"], "YouTube track quarantined; invalid video ID")
			return nil
		}
		hint := apitypes.YouTubeTrackSourcePresentationHint("video")
		if v, exists := song["hasVideo"]; exists {
			if b, ok := v.(bool); ok {
				if !b {
					hint = "audioOnly"
				}
			} else {
				p.issue("F24", "invalid", v, "presentationHint=video")
			}
		}
		_ = track.Source.FromYouTubeTrackSource(apitypes.YouTubeTrackSource{Kind: "youtube", VideoId: videoID, CanonicalUrl: canonical, PresentationHint: hint, Playback: "officialEmbed"})
		track.Availability.State = "officialPlayerRequired"
	}
	if rawOrigin := p.legacyText(song, "syncSourceDeviceId", "F28"); p.deviceRef(rawOrigin) != "" {
		origin := p.deviceRef(rawOrigin)
		name := p.legacyText(song, "syncSourcePeerName", "F29")
		if saved := textValue(objectValue(p.root("settings")["remoteDeviceNames"])[rawOrigin]); saved != "" {
			name = saved
		}
		for _, peer := range arrayValue(p.root("settings")["syncKnownPeers"]) {
			m := objectValue(peer)
			if textValue(m["deviceId"]) == rawOrigin && textValue(m["displayName"]) != "" {
				name = textValue(m["displayName"])
			}
		}
		provenance := apitypes.ReplicaProvenance{OriginDeviceId: origin, OriginTrackId: p.legacyText(song, "syncSourceTrackId", "F30"), LastKnownDisplayName: name}
		artwork := objectValue(song["syncArtwork"])
		if artwork != nil {
			provenance.UnverifiedArtworkName = pointer(textValue(artwork["full"]))
			provenance.Quarantined = pointer(true)
			provenance.OriginalValue = map[string]any{"syncArtwork": artwork}
			for _, field := range []string{"F31", "F56", "F57"} {
				p.issue(field, "missing", nil, "remote artwork names retained in ReplicaProvenance; verify hash on acquisition")
			}
		}
		if counts := objectValue(song["syncPlayCount"]); counts != nil {
			if count, exists := counts["count"]; exists {
				provenance.OriginCountRaw = pointer(string(encode(count)))
			}
			if provenance.OriginalValue == nil {
				provenance.OriginalValue = map[string]any{}
			}
			provenance.OriginalValue.(map[string]any)["syncPlayCount"] = counts
		}
		p.add(storage.ReplicaProvenance, id, provenance)
		if provenance.OriginTrackId != "" {
			replicaKey := origin + "\x00" + provenance.OriginTrackId
			p.replicas[replicaKey] = append(p.replicas[replicaKey], id)
		}
		// A catalogue advertisement does not establish that a peer is reachable.
		if !track.Availability.LocalAudio && kind == "file" {
			track.Availability.State = "remote"
			track.Availability.RemoteDeviceIds = []string{origin}
		}
	}
	p.artwork(track, song)
	p.tracks[id] = track
	p.songs[id] = song
	p.trackOrder = append(p.trackOrder, id)
	match := legacyMatchKey(song)
	p.matches[match] = append(p.matches[match], id)
	return nil
}

var videoPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func youtubeURL(raw string) (string, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", "", false
	}
	var id string
	switch strings.ToLower(u.Hostname()) {
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
		if u.Path == "/watch" {
			id = u.Query().Get("v")
		} else {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) == 2 && (parts[0] == "embed" || parts[0] == "shorts") {
				id = parts[1]
			}
		}
	}
	if !videoPattern.MatchString(id) {
		return "", "", false
	}
	return id, "https://www.youtube.com/watch?v=" + id, true
}

// legacyMatchParts is the normalised artist, album and title (with the path
// base name for untitled songs) that legacyMatchKey hashes before the duration.
func legacyMatchParts(song map[string]any) string {
	normal := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(s))), " ") }
	artist, album, title := normal(textValue(song["artist"])), normal(textValue(song["album"])), normal(textValue(song["title"]))
	if artist == "" && album == "" && title == "" {
		title = normal(filepath.Base(textValue(song["path"])))
	}
	return fmt.Sprintf("%s|%s|%s", artist, album, title)
}
func legacyMatchKey(song map[string]any) string {
	duration, _ := number(song["duration"])
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%.0f", legacyMatchParts(song), math.Round(duration))))
	return hex.EncodeToString(sum[:])
}
func (p *planner) artwork(track *apitypes.Track, song map[string]any) {
	raw := song["artwork"]
	art := objectValue(raw)
	if url, ok := raw.(string); ok && url != "" {
		p.issue("F19", "missing", url, "artwork URL archived; fetch and validate before asset registration")
	} else if raw != nil && art == nil {
		p.issue("F19", "invalid", raw, "artwork unknown; original archived")
	}
	var renditions []apitypes.ArtworkRendition
	for _, spec := range []struct{ key, field, kind string }{{"full", "F42", "original"}, {"thumbnail", "F43", "thumbnail"}} {
		name := p.legacyText(art, spec.key, spec.field)
		if name == "" {
			continue
		}
		inputName := filepath.Join("Artworks", name)
		data, ok := p.result.inputs[inputName]
		if spec.key == "thumbnail" {
			if nested, exists := p.result.inputs[filepath.Join("Artworks", "thumbnails", name)]; exists {
				inputName = filepath.Join("Artworks", "thumbnails", name)
				data = nested
				ok = true
			}
		}
		if !ok || filepath.Base(name) != name {
			p.issue(spec.field, "missing", name, "artwork missing; original name archived")
			continue
		}
		format, err := artworkFormat(data)
		if err != nil {
			p.issue(spec.field, "invalid", name, "invalid artwork quarantined")
			continue
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		assetID := "asset_" + hash
		renditionID := "rendition_" + hash
		renditions = append(renditions, apitypes.ArtworkRendition{AssetId: assetID, RenditionId: renditionID, Kind: apitypes.ArtworkRenditionKind(spec.kind), Sha256: hash, ByteSize: strconv.Itoa(len(data))})
		p.result.IDMappings["artworkFile:"+assetID] = inputName
		p.addOnce(storage.Assets, assetID, apitypes.Asset{AssetId: assetID, Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "image/" + format})
	}
	if len(renditions) > 0 {
		artworkID := "artwork_" + renditions[0].Sha256
		track.ArtworkId = &artworkID
		p.add(storage.ArtworkAssociations, track.Id, apitypes.ArtworkAssociation{ArtworkId: artworkID, Renditions: renditions})
		p.addOnce(storage.ArtworkDescriptors, artworkID, apitypes.ArtworkDescriptor{ArtworkId: artworkID, Renditions: renditions, Availability: apitypes.ArtworkAvailability{State: "local"}})
		if stem := textValue(song["artworkId"]); stem != "" {
			p.result.IDMappings["artwork:"+stem] = artworkID
		}
	} else {
		if v, exists := song["artworkId"]; exists {
			p.issue("F20", "missing", v, "no verified image; artworkId omitted")
		}
		if remote := objectValue(song["syncArtwork"]); remote != nil {
			state := apitypes.ArtworkAvailabilityState("unavailable")
			if remote["available"] == true {
				state = "remoteUnverified"
			}
			p.add(storage.RemoteArtworkAvailability, track.Id, apitypes.ArtworkAvailability{State: state})
		}
	}
}

// artworkFormat verifies the image header and, for WebP, the complete RIFF chunk
// boundaries. The migration hashes the original bytes without transcoding.
func artworkFormat(data []byte) (string, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		_, format, err := image.DecodeConfig(bytes.NewReader(data))
		return format, err
	}
	if uint64(binary.LittleEndian.Uint32(data[4:8]))+8 != uint64(len(data)) {
		return "", fmt.Errorf("invalid WebP container length")
	}
	imageChunk := false
	for offset := 12; offset < len(data); {
		if len(data)-offset < 8 {
			return "", fmt.Errorf("truncated WebP chunk")
		}
		kind := string(data[offset : offset+4])
		size := uint64(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		end := uint64(offset) + 8 + size
		if end > uint64(len(data)) {
			return "", fmt.Errorf("invalid WebP chunk length")
		}
		payload := data[offset+8 : int(end)]
		switch kind {
		case "VP8 ":
			if len(payload) < 10 || payload[0]&1 != 0 || !bytes.Equal(payload[3:6], []byte{0x9d, 0x01, 0x2a}) || binary.LittleEndian.Uint16(payload[6:8])&0x3fff == 0 || binary.LittleEndian.Uint16(payload[8:10])&0x3fff == 0 {
				return "", fmt.Errorf("invalid WebP VP8 frame header")
			}
			imageChunk = true
		case "VP8L":
			if len(payload) < 5 || payload[0] != 0x2f || payload[4]>>5 != 0 {
				return "", fmt.Errorf("invalid WebP lossless frame header")
			}
			imageChunk = true
		case "ANMF":
			// An animation frame carries image data in its own sub-chunks, so
			// an extended (VP8X) animated WebP has no top-level VP8/VP8L chunk.
			imageChunk = true
		}
		offset = int(end + size%2)
		if offset > len(data) {
			return "", fmt.Errorf("missing WebP chunk padding")
		}
	}
	if !imageChunk {
		return "", fmt.Errorf("WebP container has no image frame")
	}
	return "webp", nil
}
func (p *planner) playlists() {
	for _, name := range sortedKeys(p.result.inputs) {
		if filepath.Dir(name) != "Playlists" || filepath.Ext(name) != ".m3u8" {
			continue
		}
		id := p.id("playlist", name)
		title := strings.TrimSuffix(filepath.Base(name), ".m3u8")
		p.playlistKeys[title] = id
		position := 0
		for offset, line := range strings.Split(string(p.result.inputs[name]), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			ids := unique(p.paths[line])
			if len(ids) == 0 {
				ids = unique(p.paths[p.normalisePath(line)])
			}
			if len(ids) != 1 {
				p.issue("playlist", "ambiguous", line, "unresolved playlist entry retained in backup")
				continue
			}
			entryID := p.id("playlistEntry", fmt.Sprintf("%s:%d", name, offset))
			p.add(storage.PlaylistEntries, entryID, apitypes.PlaylistEntry{EntryId: entryID, TrackId: ids[0], Position: position})
			p.result.IDMappings["playlistEntryParent:"+entryID] = id
			position++
		}
		p.add(storage.Playlists, id, apitypes.Playlist{Id: id, Title: title, Revision: "0", EntryCount: position, EntriesPageRef: page("playlists/" + id + "/entries")})
	}
}
func (p *planner) collectionPreferences() {
	for _, key := range sortedKeys(p.root("collection-shuffle")) {
		value := p.root("collection-shuffle")[key]
		kind, legacy, ok := strings.Cut(key, ":")
		if !ok {
			p.issue("A06", "invalid", key, "invalid collection preference archived")
			continue
		}
		id := ""
		if kind == "album" {
			id = p.albumKeys[strings.ToLower(strings.TrimSpace(legacy))]
		}
		if kind == "playlist" {
			id = p.playlistKeys[legacy]
		}
		if id == "" || (value != "on" && value != "off") {
			p.issue("A06", "ambiguous", key, "unresolved collection preference archived")
			continue
		}
		p.add(storage.CollectionPreferences, id, apitypes.CollectionPreference{CollectionId: id, Revision: "0", Shuffle: apitypes.CollectionPreferenceShuffle(textValue(value))})
	}
}
func (p *planner) selectionStatistics() {
	for _, id := range sortedKeys(p.root("analysed-queue")) {
		raw := objectValue(p.root("analysed-queue")[id])
		if _, ok := p.tracks[id]; !ok {
			// The keys are legacy track IDs as stored; a track that was
			// quarantined or repaired under a new ID has no migrated track to
			// attach the score to, so the statistic must not be orphaned.
			p.issue("F38", "invalid", raw, "selection statistic names no migrated track; quarantined")
			continue
		}
		score, ok := number(raw["score"])
		if !ok {
			p.issue("F38", "invalid", raw, "selection statistic quarantined")
			continue
		}
		stat := apitypes.SelectionStatistic{Score: score, AlgorithmVersion: "legacy"}
		if at, ok := parseTime(raw["lastSkipped"]); ok {
			stat.LastSkippedAt = &at
		} else if _, exists := raw["lastSkipped"]; exists {
			p.issue("F39", "invalid", raw, "selection timestamp archived; timestamp not invented")
		}
		p.add(storage.SelectionStatistics, id, stat)
	}
}
func unique(ids []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out
}
