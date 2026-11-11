package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/uxsync"
)

const syncPlayEventsStoreName = "sync-play-events"
const syncPlayCountBaseStoreName = "playcounts-base"
const syncPlayCountBaseMigrationStoreName = "playcounts-base-migration"
const syncRemoteCatalogStoreName = "sync-remote-catalog"
const syncDeviceIDSettingsKey = "syncDeviceId"
const syncKnownPeersSettingsKey = "syncKnownPeers"
const syncMinFreeSpaceGBSettingsKey = "syncMinFreeSpaceGB"
const syncCachePolicySettingsKey = "syncCachePolicy"
const syncPreferredFormatSettingsKey = "syncPreferredFormat"

type syncLibraryEventsRequest struct {
	DeviceID   string             `json:"deviceId"`
	PlayEvents []uxsync.PlayEvent `json:"playEvents"`
}

type syncLibraryEventsResponse struct {
	Accepted int             `json:"accepted"`
	Ack      uxsync.EventAck `json:"ack"`
}

type syncIdentityResponse struct {
	Role                         string                  `json:"role,omitempty"`
	DeviceID                     string                  `json:"deviceId"`
	DisplayName                  string                  `json:"displayName"`
	Hostname                     string                  `json:"hostname"`
	ProtocolVersion              string                  `json:"protocolVersion"`
	MinCompatibleProtocolVersion string                  `json:"minCompatibleProtocolVersion,omitempty"`
	SchemaVersion                string                  `json:"schemaVersion,omitempty"`
	Capabilities                 []string                `json:"capabilities,omitempty"`
	Roles                        []string                `json:"roles"`
	Negotiation                  syncProtocolNegotiation `json:"negotiation,omitempty"`
	Extensions                   map[string]interface{}  `json:"extensions,omitempty"`
}

type SyncDeviceRecord struct {
	DeviceID    string   `json:"deviceId"`
	DisplayName string   `json:"displayName"`
	BaseURL     string   `json:"baseUrl,omitempty"`
	Roles       []string `json:"roles,omitempty"`
	Paired      bool     `json:"paired"`
	LastSeenAt  string   `json:"lastSeenAt,omitempty"`
}

type syncKnownPeerRecord struct {
	DeviceID    string   `json:"deviceId"`
	DisplayName string   `json:"displayName"`
	BaseURL     string   `json:"baseUrl"`
	Roles       []string `json:"roles,omitempty"`
	LastSeenAt  string   `json:"lastSeenAt"`
}

func registerSyncRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("/v1/sync/library/events", app.syncLibraryEventsHandler)
}

func (a *App) ListSyncDevices() ([]SyncDeviceRecord, error) {
	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		return []SyncDeviceRecord{}, nil
	}

	recordsByID := map[string]SyncDeviceRecord{}
	for _, known := range decodeSyncKnownPeerRecords(settings[syncKnownPeersSettingsKey]) {
		deviceID := strings.TrimSpace(known.DeviceID)
		if deviceID == "" {
			continue
		}
		displayName := normaliseSyncDisplayName(known.DisplayName)
		if displayName == "" || displayName == "UX Music" {
			displayName = deviceID
		}
		recordsByID[deviceID] = SyncDeviceRecord{
			DeviceID:    deviceID,
			DisplayName: displayName,
			BaseURL:     strings.TrimRight(strings.TrimSpace(known.BaseURL), "/"),
			Roles:       known.Roles,
			Paired:      false,
			LastSeenAt:  strings.TrimSpace(known.LastSeenAt),
		}
	}

	for _, deviceID := range deviceAuthTokenDeviceIDs(settings[deviceAuthTokensSettingsKey]) {
		record := recordsByID[deviceID]
		record.DeviceID = deviceID
		if strings.TrimSpace(record.DisplayName) == "" {
			record.DisplayName = deviceID
		}
		record.Paired = true
		recordsByID[deviceID] = record
	}

	records := make([]SyncDeviceRecord, 0, len(recordsByID))
	for _, record := range recordsByID {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].DisplayName == records[j].DisplayName {
			return records[i].DeviceID < records[j].DeviceID
		}
		return records[i].DisplayName < records[j].DisplayName
	})
	return records, nil
}

func normaliseSyncBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", fmt.Errorf("missing sync peer URL")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("invalid sync peer URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("unsupported sync peer URL scheme")
	}
	parsed.Path = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

func fetchSyncIdentity(ctx context.Context, baseURL string) (syncIdentityResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/identity", nil)
	if err != nil {
		return syncIdentityResponse{}, err
	}
	req.Header.Set(syncProtocolVersionHeader, syncProtocolVersion)
	req.Header.Set(syncSchemaVersionHeader, syncSchemaVersion)
	req.Header.Set(syncCapabilitiesHeader, syncCapabilitiesCSV())
	resp, err := syncHTTPClient().Do(req)
	if err != nil {
		return syncIdentityResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return syncIdentityResponse{}, fmt.Errorf("sync identity request failed: %s", resp.Status)
	}
	var identity syncIdentityResponse
	if err := json.NewDecoder(resp.Body).Decode(&identity); err != nil {
		return syncIdentityResponse{}, err
	}
	identity.DeviceID = strings.TrimSpace(identity.DeviceID)
	identity.DisplayName = strings.TrimSpace(identity.DisplayName)
	identity.Hostname = strings.TrimSpace(identity.Hostname)
	identity.ProtocolVersion = strings.TrimSpace(identity.ProtocolVersion)
	if identity.DeviceID == "" {
		return syncIdentityResponse{}, fmt.Errorf("sync identity response did not include a device id")
	}
	if !syncProtocolVersionsCompatible(identity.ProtocolVersion, syncProtocolVersion) {
		return syncIdentityResponse{}, fmt.Errorf("sync peer protocol is not compatible: remote=%s local=%s", identity.ProtocolVersion, syncProtocolVersion)
	}
	return identity, nil
}

func syncHTTPClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Second}
}

func syncIdentityDisplayName(identity syncIdentityResponse) string {
	if identity.DisplayName != "" {
		return identity.DisplayName
	}
	if identity.Hostname != "" {
		return identity.Hostname
	}
	return identity.DeviceID
}

func rememberSyncKnownPeer(peer syncKnownPeerRecord) error {
	peer.DeviceID = strings.TrimSpace(peer.DeviceID)
	peer.DisplayName = normaliseSyncDisplayName(peer.DisplayName)
	peer.BaseURL = strings.TrimRight(strings.TrimSpace(peer.BaseURL), "/")
	if peer.DeviceID == "" || peer.BaseURL == "" {
		return nil
	}
	if peer.LastSeenAt == "" {
		peer.LastSeenAt = time.Now().UTC().Format(time.RFC3339)
	}

	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		settings = map[string]interface{}{}
	}
	records := decodeSyncKnownPeerRecords(settings[syncKnownPeersSettingsKey])
	updated := false
	for i := range records {
		if records[i].DeviceID == peer.DeviceID {
			records[i] = peer
			updated = true
			break
		}
	}
	if !updated {
		records = append(records, peer)
	}
	settings[syncKnownPeersSettingsKey] = records
	return store.Instance.Save("settings", settings)
}

func decodeSyncKnownPeerRecords(raw interface{}) []syncKnownPeerRecord {
	if raw == nil {
		return nil
	}
	bytes, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var records []syncKnownPeerRecord
	if err := json.Unmarshal(bytes, &records); err != nil {
		return nil
	}
	return records
}

func syncKnownPeerRecordToMDNSPeer(record syncKnownPeerRecord) (uxsync.MDNSPeer, bool) {
	baseURL := strings.TrimRight(strings.TrimSpace(record.BaseURL), "/")
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" {
		return uxsync.MDNSPeer{}, false
	}
	port := parseLANServerPort()
	if parsed.Port() != "" {
		if parsedPort, err := strconv.Atoi(parsed.Port()); err == nil {
			port = parsedPort
		}
	}
	host := parsed.Hostname()
	return uxsync.MDNSPeer{
		DeviceID:        strings.TrimSpace(record.DeviceID),
		DisplayName:     normaliseSyncDisplayName(record.DisplayName),
		Host:            host,
		Hosts:           []string{host},
		Port:            port,
		HostName:        host,
		ProtocolVersion: syncProtocolVersion,
		SchemaVersion:   syncSchemaVersion,
		Capabilities:    syncCapabilities(),
		Roles:           record.Roles,
	}, true
}

func syncRemoteBaseURL(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if host == "" {
		return ""
	}
	// Pairing payloads provide the peer's own base URL when available; this is
	// only the legacy fallback. Contact-time reachability recovery fixes a
	// stale or missing peer port before sync requests are sent.
	return "https://" + net.JoinHostPort(host, strconv.Itoa(parseLANServerPort()))
}

func syncLocalBaseURL() string {
	address := strings.TrimSpace(GetLANServerAddress())
	if address == "" {
		address = net.JoinHostPort("localhost", strconv.Itoa(parseLANServerPort()))
	}
	return "https://" + address
}

func (a *App) syncLibraryEventsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req syncLibraryEventsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	req.DeviceID = strings.TrimSpace(req.DeviceID)
	normalisePlayEventDevices(req.DeviceID, req.PlayEvents)

	existing, err := loadSyncPlayEvents()
	if err != nil {
		writeAPIError(w, "failed to load sync play events", http.StatusInternalServerError)
		return
	}

	merged := uxsync.MergePlayEvents(existing, req.PlayEvents)
	if err := store.Instance.Save(syncPlayEventsStoreName, merged); err != nil {
		writeAPIError(w, "failed to save sync play events", http.StatusInternalServerError)
		return
	}
	if err := applyIncomingSyncPlayEventsToPlayCounts(syncNewPlayEvents(existing, req.PlayEvents)); err != nil {
		writeAPIError(w, "failed to apply sync play counts", http.StatusInternalServerError)
		return
	}
	a.emitPlayCountsUpdated()

	writeJSON(w, syncLibraryEventsResponse{
		Accepted: len(req.PlayEvents),
		Ack: uxsync.EventAck{
			DeviceID:          req.DeviceID,
			MaxDeviceSequence: maxDeviceSequence(req.DeviceID, req.PlayEvents),
			AckedEventIDs:     eventIDs(req.PlayEvents),
		},
	})
}

func (a *App) emitPlayCountsUpdated() {
	if a == nil || a.ctx == nil {
		return
	}
	counts, err := store.Instance.LoadMap("playcounts")
	if err != nil {
		return
	}
	a.emit("play-counts-updated", counts)
}

func loadSyncPlayEvents() ([]uxsync.PlayEvent, error) {
	raw, err := store.Instance.Load(syncPlayEventsStoreName)
	if err != nil || raw == nil {
		return []uxsync.PlayEvent{}, err
	}
	bytes, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var events []uxsync.PlayEvent
	if err := json.Unmarshal(bytes, &events); err != nil {
		return nil, err
	}
	return events, nil
}

func normalisePlayEventDevices(deviceID string, events []uxsync.PlayEvent) {
	if deviceID == "" {
		return
	}
	for i := range events {
		if strings.TrimSpace(events[i].DeviceID) == "" {
			events[i].DeviceID = deviceID
		}
	}
}

func maxDeviceSequence(deviceID string, events []uxsync.PlayEvent) int64 {
	var max int64
	for _, event := range events {
		if deviceID != "" && event.DeviceID != deviceID {
			continue
		}
		if event.DeviceSequence > max {
			max = event.DeviceSequence
		}
	}
	return max
}

func eventIDs(events []uxsync.PlayEvent) []string {
	ids := make([]string, 0, len(events))
	for _, event := range events {
		id := strings.TrimSpace(event.EventID)
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

var advertiseMDNSFunc = uxsync.AdvertiseMDNS

func (ws *LANServer) startSyncMDNS() {
	if networkIsolated() || loopbackOnly() {
		return
	}
	status := GetLANServerStatus()
	if !status.Listening || status.Port <= 0 {
		return
	}
	info := syncMDNSAdvertiseInfo(ensureSyncDeviceID(), syncDisplayName())
	advertisement, err := advertiseMDNSFunc(info, status.Port)
	if err != nil {
		fmt.Printf("[Sync] mDNS advertise failed: %v\n", err)
		return
	}
	ws.syncInfo = info
	ws.syncMDNS = advertisement
	fmt.Printf("[Sync] mDNS advertising %s on %s.%s:%d\n", info.DisplayName, uxsync.MDNSServiceType, uxsync.MDNSDomain, status.Port)
}

func syncMDNSAdvertiseInfo(deviceID, displayName string) uxsync.MDNSAdvertiseInfo {
	roles := []string{}
	for _, role := range phase3adapters.LocalIdentityRoles() {
		roles = append(roles, string(role))
	}
	return uxsync.MDNSAdvertiseInfo{
		DeviceID:        strings.TrimSpace(deviceID),
		DisplayName:     normaliseSyncDisplayName(displayName),
		ProtocolVersion: syncProtocolVersion,
		SchemaVersion:   syncSchemaVersion,
		Capabilities:    syncCapabilities(),
		Roles:           roles,
	}
}

func ensureSyncDeviceID() string {
	settings, err := store.Instance.LoadMap("settings")
	if err == nil {
		if deviceID, ok := settings[syncDeviceIDSettingsKey].(string); ok && strings.TrimSpace(deviceID) != "" {
			return strings.TrimSpace(deviceID)
		}
	}
	if settings == nil {
		settings = map[string]interface{}{}
	}
	deviceID := "dev_" + randomHex(16)
	settings[syncDeviceIDSettingsKey] = deviceID
	if err := store.Instance.Save("settings", settings); err != nil {
		fmt.Printf("[Sync] Failed to save device id: %v\n", err)
	}
	return deviceID
}

func syncDisplayName() string {
	if hostname, err := os.Hostname(); err == nil && strings.TrimSpace(hostname) != "" {
		return normaliseSyncDisplayName(hostname)
	}
	return "UX Music"
}

func normaliseSyncDisplayName(raw string) string {
	name := strings.TrimSpace(raw)
	name = strings.TrimSuffix(name, ".")
	if strings.HasSuffix(strings.ToLower(name), ".local") {
		name = strings.TrimSuffix(name[:len(name)-len(".local")], ".")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "UX Music"
	}
	return name
}

func parseLANServerPort() int {
	status := GetLANServerStatus()
	if status.Listening && status.Port > 0 {
		return status.Port
	}
	return lanServerPreferredPort
}

func splitSyncMDNSText(item string) (string, string) {
	key, value, ok := strings.Cut(item, "=")
	if !ok {
		return strings.TrimSpace(item), ""
	}
	return strings.TrimSpace(key), strings.TrimSpace(value)
}
