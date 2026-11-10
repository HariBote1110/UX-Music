package migration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

// contractDeviceID is the id pattern every stored device must match.
var contractDeviceID = regexp.MustCompile(`^dev_.+$`)

// allZeroDeviceID matches the all-zero UUID the legacy app wrote for no device.
var allZeroDeviceID = regexp.MustCompile(`^(dev_)?0{8}-0{4}-0{4}-0{4}-0{12}$`)

// deviceRef maps a legacy device id to the contract id stored for that device and
// records the pair in the migration id mappings. Ids already in contract form are
// kept; others get a dev_ prefix. It returns "" for an empty or all-zero id, which
// names no device. The mapping is idempotent, so every reference gets the same id.
func (p *planner) deviceRef(legacy string) string {
	if legacy == "" || allZeroDeviceID.MatchString(legacy) {
		return ""
	}
	id := legacy
	if !contractDeviceID.MatchString(id) {
		id = "dev_" + legacy
	}
	p.result.IDMappings["device:"+legacy] = id
	return id
}

// remoteOrigin returns the contract id of the device a song was synced from, or ""
// when the song is local or its origin names no device.
func (p *planner) remoteOrigin(song map[string]any) string {
	return p.deviceRef(textValue(song["syncSourceDeviceId"]))
}

func defaultSettings() apitypes.Settings {
	return apitypes.Settings{Revision: "0",
		Playback: apitypes.PlaybackSettings{DefaultRepeat: "off", DefaultVolume: 1, TargetLufs: -18, SelectionPolicy: "normal", Equaliser: apitypes.Equaliser{Bands: []apitypes.EqualiserBand{}}},
		Library:  apitypes.LibrarySettings{ScanPolicy: "manual", ImportPolicy: "copy"},
		Import:   apitypes.ImportSettings{CdRipMode: "secure", DiscEncoding: apitypes.DiscEncoding{Format: "flac"}},
		Cache:    apitypes.CachePolicy{MinimumFreeBytes: "0", QuotaBytes: "0", EvictionPolicy: "manual", PreferredProfile: "original"},
		Platform: apitypes.PlatformSettings{HiddenOutputIds: []string{}},
	}
}
func (p *planner) settings() error {
	raw := p.root("settings")
	s := defaultSettings()
	enum := func(key, field string, values map[string]string, def string) string {
		value, exists := raw[key]
		if !exists {
			return def
		}
		if mapped, ok := values[textValue(value)]; ok {
			return mapped
		}
		p.issue(field, "invalid", value, "typed default: "+def)
		return def
	}
	s.Import.CdRipMode = apitypes.ImportSettingsCdRipMode(enum("cdRipMode", "F33", map[string]string{"paranoia": "secure", "secure": "secure", "burst": "burst"}, "secure"))
	s.Playback.DefaultRepeat = apitypes.PlaybackSettingsDefaultRepeat(enum("playbackMode", "playbackMode", map[string]string{"loop-one": "one", "loop-all": "all", "normal": "off", "off": "off"}, "off"))
	boolSetting := func(key, field string, def bool) bool {
		v, exists := raw[key]
		if !exists {
			return def
		}
		b, ok := v.(bool)
		if !ok {
			p.issue(field, "invalid", v, "typed boolean default")
			return def
		}
		return b
	}
	s.Playback.DefaultShuffle = boolSetting("isShuffled", "F34", false)
	s.Playback.Normalisation = boolSetting("normalizationEnabled", "normalizationEnabled", false)
	s.Playback.LiveCorrection = boolSetting("liveCorrectionEnabled", "liveCorrectionEnabled", false)
	if legacy, exists := raw["equalizer"]; exists && len(s.Playback.Equaliser.Bands) == 0 {
		if equaliser, ok := plannedEqualiser(legacy); ok {
			s.Playback.Equaliser = equaliser
		} else {
			p.issue("equalizer", "invalid", legacy, "legacy equalizer skipped")
		}
	}
	if v, exists := raw["volume"]; exists {
		n, ok := number(v)
		if !ok {
			p.issue("A04g", "invalid", v, "defaultVolume=1")
		} else {
			clamped := math.Max(0, math.Min(1, n))
			s.Playback.DefaultVolume = clamped
			if clamped != n {
				p.issue("A04g", "invalid", v, "defaultVolume clamped to [0,1]")
			}
		}
	}
	if v, exists := raw["targetLoudness"]; exists {
		if n, ok := number(v); ok && math.Abs(n) <= math.MaxFloat32 {
			s.Playback.TargetLufs = n
		} else {
			p.issue("targetLoudness", "invalid", v, "targetLufs=-18")
		}
	}
	s.Library.ImportPolicy = apitypes.LibrarySettingsImportPolicy(enum("importMode", "importMode", map[string]string{"copy": "copy", "reference": "reference"}, "copy"))
	s.Cache.EvictionPolicy = apitypes.CachePolicyEvictionPolicy(enum("syncCachePolicy", "A04c", map[string]string{"mirror": "manual", "selective": "lru", "lru": "lru", "leastPlayed": "leastPlayed", "manual": "manual"}, "manual"))
	s.Cache.PreferredProfile = enum("syncPreferredFormat", "A04d", map[string]string{"original": "original", "mp3_320": "mp3_320"}, "original")
	if value, exists := raw["syncMinFreeSpaceGB"]; exists {
		n, ok := number(value)
		bytes := math.Floor(n * 1024 * 1024 * 1024)
		if !ok || bytes < 0 || bytes >= math.Exp2(64) {
			p.issue("A04b", "invalid", value, "minimumFreeBytes=0")
		} else {
			s.Cache.MinimumFreeBytes = strconv.FormatUint(uint64(bytes), 10)
			p.issue("A04b", "ambiguous", value, "converted GiB to minimumFreeBytes using floor(value * 1024^3)")
		}
	}
	if v, exists := raw["analysedQueue"]; exists {
		m, ok := v.(map[string]any)
		if ok {
			if enabled, ok := m["enabled"].(bool); ok {
				if enabled {
					s.Playback.SelectionPolicy = "analysed"
				}
			} else {
				p.issue("analysedQueue", "invalid", v, "selectionPolicy=normal")
			}
		} else {
			p.issue("analysedQueue", "invalid", v, "selectionPolicy=normal")
		}
	}
	if v, exists := raw["hiddenDeviceIds"]; exists {
		ids, ok := v.([]any)
		if !ok {
			p.issue("hiddenDeviceIds", "invalid", v, "hiddenOutputIds=[]")
		} else {
			for _, id := range ids {
				if text, ok := id.(string); ok && p.outputIDs[text] != "" {
					s.Platform.HiddenOutputIds = append(s.Platform.HiddenOutputIds, p.outputIDs[text])
				} else {
					p.issue("hiddenDeviceIds", "ambiguous", id, "no verified OutputId mapping; legacy reference archived")
				}
			}
		}
	}
	ui := apitypes.UiPreferences{}
	ui.Theme = pointer(enum("uiTheme", "uiTheme", map[string]string{"default": "default", "music-center": "music-center"}, "default"))
	ui.VisualiserMode = pointer(enum("visualizerMode", "visualizerMode", map[string]string{"active": "active", "static": "static"}, "active"))
	ui.EnableEasterEggs = pointer(boolSetting("enableEasterEggs", "enableEasterEggs", false))
	removed := map[string]string{"youtubeDownloadQuality": "F35", "youtubePlaybackMode": "youtubePlaybackMode", "tv_control_token": "A05"}
	for _, key := range sortedKeys(removed) {
		field := removed[key]
		if _, exists := raw[key]; exists {
			if key == "tv_control_token" {
				p.issue(field, "removed", nil, "legacy TV control credential revoked; pair again with TLS pin")
			} else {
				p.issue(field, "removed", nil, "removed; original retained only in read-only backup")
			}
		}
	}
	p.add(storage.Settings, storage.SingletonID, s)
	p.add(storage.UiPreferences, storage.SingletonID, ui)
	p.localDevice = p.deviceRef(textValue(raw["syncDeviceId"]))
	if p.localDevice == "" {
		p.localDevice = "dev_" + p.result.Migration.InputDigest[:32]
		p.issue("F37", "missing", nil, "created deterministic local identity")
	}
	p.add(storage.LocalIdentity, storage.SingletonID, apitypes.LocalIdentity{DeviceId: p.localDevice})
	if v, exists := raw["libraryPath"]; exists {
		paths := []any{v}
		if a, ok := v.([]any); ok {
			paths = a
		}
		for i, pathValue := range paths {
			path, ok := pathValue.(string)
			if !ok || path == "" {
				p.issue("A04f", "invalid", pathValue, "invalid root archived")
				continue
			}
			path = p.normalisePath(path)
			info, err := os.Stat(path)
			available := err == nil && info.IsDir()
			id := p.id("root", fmt.Sprintf("%d:%s", i, path))
			p.add(storage.LibraryRoots, id, apitypes.LibraryRoot{RootId: id, GrantId: id, DisplayName: filepath.Base(path), Available: available})
			p.add(storage.LibraryRootLocators, id, apitypes.FileLocator{Path: path})
			if !available {
				p.issue("A04f", "missing", pathValue, "root locator retained as unavailable")
			}
		}
	}
	return p.devices(raw)
}

// plannedEqualiser converts a legacy `equalizer` object. It requires a boolean `active`; a present but
// non-numeric preamp or simple control makes the whole value malformed.
func plannedEqualiser(value any) (apitypes.Equaliser, bool) {
	legacy, ok := value.(map[string]any)
	if !ok {
		return apitypes.Equaliser{}, false
	}
	active, ok := legacy["active"].(bool)
	if !ok {
		return apitypes.Equaliser{}, false
	}
	numbers := map[string]float64{}
	for _, key := range []string{"preamp", "bass", "mid", "treble"} {
		v, exists := legacy[key]
		if !exists {
			continue
		}
		n, ok := number(v)
		if !ok {
			return apitypes.Equaliser{}, false
		}
		numbers[key] = n
	}
	bands := []float64{}
	for _, v := range arrayValue(legacy["bands"]) {
		n, _ := number(v)
		bands = append(bands, n)
	}
	return ContractEqualiser(LegacyEqualiser{Active: active, Preamp: numbers["preamp"], Bands: bands, Bass: numbers["bass"], Mid: numbers["mid"], Treble: numbers["treble"]}), true
}

func (p *planner) devices(raw map[string]any) error {
	peers := map[string]map[string]any{}
	names := map[string]string{}
	if value, exists := raw["syncKnownPeers"]; exists {
		arr, ok := value.([]any)
		if !ok {
			return fmt.Errorf("legacy syncKnownPeers must be an array")
		}
		for _, value := range arr {
			peer, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("legacy syncKnownPeers entry must be an object")
			}
			id := textValue(peer["deviceId"])
			if id == "" {
				p.issue("A04a", "invalid", nil, "peer without deviceId archived in backup")
				continue
			}
			peers[id] = peer
			names[id] = textValue(peer["displayName"])
		}
	}
	for id, name := range objectValue(raw["remoteDeviceNames"]) {
		if names[id] == "" {
			names[id] = textValue(name)
		}
	}
	for id, value := range p.root("sync-remote-catalog") {
		if names[id] == "" {
			names[id] = textValue(objectValue(value)["displayName"])
		}
	}
	for _, value := range arrayValue(p.roots["library"]) {
		song := objectValue(value)
		if id := textValue(song["syncSourceDeviceId"]); id != "" && names[id] == "" {
			names[id] = textValue(song["syncSourcePeerName"])
		}
	}
	tokens := objectValue(raw["deviceAuthTokens"])
	if value, exists := raw["deviceAuthTokens"]; exists && tokens == nil {
		return fmt.Errorf("legacy deviceAuthTokens must be an object: %T", value)
	}
	for id := range tokens {
		if _, exists := names[id]; !exists {
			names[id] = ""
		}
	}
	for id := range peers {
		if _, exists := names[id]; !exists {
			names[id] = ""
		}
	}
	now := p.result.Migration.CompletedAt
	seen := map[string]string{}
	for _, legacyID := range sortedKeys(names) {
		// Storage and every reference use the contract id; the legacy id stays in the mapping.
		id := p.deviceRef(legacyID)
		if id == "" {
			p.issue("A04a", "invalid", legacyID, "empty or all-zero device id names no device; no record created, original archived in backup")
			continue
		}
		if prior, clash := seen[id]; clash {
			p.issue("A04a", "ambiguous", legacyID, "device id collides with "+prior+" after contract prefixing; no record created")
			continue
		}
		seen[id] = legacyID
		p.add(storage.Devices, id, apitypes.Device{DeviceId: id, DisplayName: names[legacyID], CredentialExpiresAt: now, RevokedAt: &now, Revision: "0", Roles: []apitypes.DeviceRoles{}, Scopes: []apitypes.FeatureScope{}, ReportRelayDeviceIds: []string{}})
		legacy := apitypes.LegacyDeviceRecord{DeviceId: id, NeedsPairing: true}
		if address := textValue(peers[legacyID]["baseUrl"]); address != "" {
			legacy.LegacyAddress = &address
		}
		p.add(storage.LegacyDevices, id, legacy)
		// Both directions' old credentials are revoked, never granted new scopes.
		secrets := map[string]string{}
		if token := textValue(tokens[legacyID]); token != "" {
			secrets["deviceAuthToken"] = token
		}
		if token := textValue(peers[legacyID]["token"]); token != "" {
			secrets["peerToken"] = token
		}
		if len(secrets) > 0 {
			secret := encode(secrets)
			p.result.secrets[id] = secret
			token := secrets["deviceAuthToken"]
			if token == "" {
				token = secrets["peerToken"]
			}
			hash := sha256.Sum256([]byte(token))
			p.add(storage.Credentials, id, apitypes.CredentialRecord{DeviceId: id, TokenHash: hex.EncodeToString(hash[:]), Scopes: []apitypes.FeatureScope{}, CreatedAt: now, ExpiresAt: now, RevokedAt: &now, CredentialGeneration: "0", SecretRef: "pending:" + id, NeedsPairing: true})
			p.issue("F36", "removed", nil, "legacy credentials revoked and archived in SecretStore; TLS-pinned re-pairing required")
		}
	}
	return nil
}
func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}
func unsigned(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseUint(string(n), 10, 64)
	return i, err == nil
}
func (p *planner) positive(v any, field string) *int {
	if v == nil {
		return nil
	}
	n, ok := unsigned(v)
	if ok && n == 0 {
		return nil
	}
	if !ok || n > 9007199254740991 {
		p.issue(field, "invalid", v, "unknown positive integer; original archived")
		return nil
	}
	return pointer(int(n))
}
func (p *planner) normalisePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(p.dir, path))
}
func parseTime(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	return t.UTC(), err == nil && !t.IsZero()
}

func (p *planner) legacyText(raw map[string]any, key, field string) string {
	value, exists := raw[key]
	if !exists {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		p.issue(field, "invalid", value, "text defaulted to empty; original archived")
	}
	return text
}
