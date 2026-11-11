package server

import (
	"strings"
)

const syncProtocolVersion = "1.0"
const syncSchemaVersion = "2026-06-09"
const syncProtocolVersionHeader = "X-UX-Music-Sync-Protocol-Version"
const syncSchemaVersionHeader = "X-UX-Music-Sync-Schema-Version"
const syncCapabilitiesHeader = "X-UX-Music-Sync-Capabilities"

var syncProtocolCapabilities = []string{
	"identity.v1",
	"discovery.mdns.v1",
	"pairing.code.v1",
	"pairing.redeem.v1",
	"library.events.v1",
	"library.snapshot.v1",
	"library.asset-file.v1",
	"library.artwork.v1",
	"library.import.v1",
	"library.storage-safety.v1",
	"library.transfer-progress.v1",
	"library.transcode.mp3-320.v1",
	"library.auto-sync.v1",
}

type syncProtocolNegotiation struct {
	RequestedProtocolVersion string   `json:"requestedProtocolVersion,omitempty"`
	RequestedSchemaVersion   string   `json:"requestedSchemaVersion,omitempty"`
	RequestedCapabilities    []string `json:"requestedCapabilities,omitempty"`
	SelectedProtocolVersion  string   `json:"selectedProtocolVersion"`
	SelectedSchemaVersion    string   `json:"selectedSchemaVersion"`
	AcceptedCapabilities     []string `json:"acceptedCapabilities"`
	Compatible               bool     `json:"compatible"`
	Warnings                 []string `json:"warnings,omitempty"`
}

func syncProtocolVersionsCompatible(requested, current string) bool {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return true
	}
	return protocolMajor(requested) == protocolMajor(current)
}

func protocolMajor(version string) string {
	major, _, _ := strings.Cut(strings.TrimSpace(version), ".")
	return major
}

func syncCapabilities() []string {
	return append([]string{}, syncProtocolCapabilities...)
}

func syncCapabilitiesCSV() string {
	return strings.Join(syncCapabilities(), ",")
}

func parseCSVTokens(value string) []string {
	parts := strings.Split(value, ",")
	tokens := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" || seen[token] {
			continue
		}
		seen[token] = true
		tokens = append(tokens, token)
	}
	return tokens
}

func containsCSVToken(value, token string) bool {
	for _, item := range parseCSVTokens(value) {
		if item == token {
			return true
		}
	}
	return false
}
