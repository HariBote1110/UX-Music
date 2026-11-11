package server

const syncProtocolVersion = "1.0"
const syncSchemaVersion = "2026-06-09"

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

func syncCapabilities() []string {
	return append([]string{}, syncProtocolCapabilities...)
}
