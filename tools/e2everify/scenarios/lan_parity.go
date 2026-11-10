package scenarios

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "82-lan-parity", Run: runLANParityScenario}) }

const parityDevice = "dev_e2everify_parity"

// runLANParityScenario pairs one device and calls every parameterless GET query operation
// that the LAN transport carries, once over IPC and once over LAN with the device token.
// The classifications must agree; the three list operations must return the same item ids.
func runLANParityScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	dev, err := pairLANDevice(ctx, s, parityDevice, "e2e parity device")
	if err != nil {
		c.expect("lan-parity.pair", false, "", "pairing for parity failed: "+err.Error())
		return c.out
	}
	defer revokeLANDevice(ctx, s, dev)

	var mismatches []string
	var checked int
	for _, op := range registry.Operations {
		if !isLANParityOperation(op) {
			continue
		}
		if len(s.inv.RequiredQueryParams(op.ID)) > 0 {
			continue
		}
		checked++
		ipc := s.Probe(ctx, op.ID, invoke.Input{})
		lan := s.CallLAN(ctx, dev.invoker, op.ID, invoke.Input{})
		if ipc.Outcome != lan.Outcome {
			mismatches = append(mismatches, fmt.Sprintf("%s ipc=%s lan=%s (lan %d %s)", op.ID, ipc.Outcome, lan.Outcome, lan.Status, lan.ErrorCode))
			continue
		}
		if ipc.Outcome == invoke.OutcomePass && (op.ID == "listTracks" || op.ID == "listAlbums" || op.ID == "listPlaylists") {
			a, _ := itemIDs(ipc.Decoded)
			b, _ := itemIDs(lan.Decoded)
			sort.Strings(a)
			sort.Strings(b)
			if strings.Join(a, ",") != strings.Join(b, ",") {
				mismatches = append(mismatches, fmt.Sprintf("%s item ids differ between IPC and LAN", op.ID))
			}
		}
	}
	c.expect("lan-parity.classification", len(mismatches) == 0 && checked > 0,
		fmt.Sprintf("IPC and LAN agree on %d parameterless GET query operations", checked),
		fmt.Sprintf("%d of %d disagree: %s", len(mismatches), checked, strings.Join(mismatches, "; ")))
	return c.out
}

// isLANParityOperation selects GET query operations that the LAN transport carries without path parameters.
func isLANParityOperation(op registry.Operation) bool {
	if op.Method != getMethod || op.CallClass != queryCallClass || strings.Contains(op.Path, "{") {
		return false
	}
	for _, t := range op.Transports {
		if t == registry.LAN {
			return true
		}
	}
	return false
}
