package server

import (
	"fmt"
	"os"
	"strings"

	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/uxsync"
)

const syncDeviceIDSettingsKey = "syncDeviceId"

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
	if err != nil {
		// The settings could not be read; saving a fresh map holding only
		// the device id would wipe every other setting. Use an ephemeral id
		// for this run and persist nothing.
		return "dev_" + randomHex(16)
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

func splitSyncMDNSText(item string) (string, string) {
	key, value, ok := strings.Cut(item, "=")
	if !ok {
		return strings.TrimSpace(item), ""
	}
	return strings.TrimSpace(key), strings.TrimSpace(value)
}
