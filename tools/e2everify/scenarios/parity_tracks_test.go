package scenarios

import (
	"testing"

	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/parity"
)

func findAssertion(t *testing.T, as []matrix.Assertion, name string) matrix.Assertion {
	t.Helper()
	for _, a := range as {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("assertion %s not found", name)
	return matrix.Assertion{}
}

// A library that gained local files after migration: the contract has 38 ids the legacy library
// never had, and the disk-files check accounts for exactly those 38 local tracks.
func TestParityTracksAcceptsContractTracksAddedAfterMigration(t *testing.T) {
	r := parity.Report{
		Tracks: parity.TrackSection{
			Legacy:                 990,
			Contract:               1028,
			MissingFromLegacy:      make([]string, 20), // capped list
			MissingFromLegacyCount: 38,
		},
		DiskFiles: parity.DiskFilesSection{Roots: 1, OnDisk: 1020, TracksWithLocalFile: 1020, ContractWithoutLegacyID: 38},
	}
	a := findAssertion(t, parityAssertions(r, 1028), "parity.tracks")
	if !a.Pass {
		t.Fatalf("parity.tracks failed: %s", a.Message)
	}
}

func TestParityTracksFailsOnUnexplainedContractTracks(t *testing.T) {
	r := parity.Report{
		Tracks: parity.TrackSection{
			Legacy:                 990,
			Contract:               1028,
			MissingFromLegacyCount: 39,
		},
		DiskFiles: parity.DiskFilesSection{Roots: 1, ContractWithoutLegacyID: 38},
	}
	if a := findAssertion(t, parityAssertions(r, 1028), "parity.tracks"); a.Pass {
		t.Fatal("parity.tracks passed with one contract track that no disk file explains")
	}
}

func TestParityTracksFailsOnMissingFromContract(t *testing.T) {
	r := parity.Report{
		Tracks: parity.TrackSection{
			Legacy:              990,
			Contract:            989,
			MissingFromContract: []string{"legacy-id"},
		},
		DiskFiles: parity.DiskFilesSection{Roots: 1},
	}
	if a := findAssertion(t, parityAssertions(r, 989), "parity.tracks"); a.Pass {
		t.Fatal("parity.tracks passed with a legacy track missing from the contract")
	}
}
