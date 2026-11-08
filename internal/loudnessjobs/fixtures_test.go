package loudnessjobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

// Regenerate the P4-K5 normalisation fixtures from the generated Go types.
func TestWriteP4K5Fixtures(t *testing.T) {
	if os.Getenv("UXM_UPDATE_FIXTURES") != "1" {
		t.Skip("fixture update disabled")
	}
	grants := []api.GrantId{"grant_dropped_a", "grant_dropped_b"}
	gain := float64(-1.5)
	preventClipping := true
	track := "track_1"
	grant := api.GrantId("grant_dropped_a")
	values := map[string]any{
		"normalisation-create": api.NormalisationCreate{
			GrantIds: &grants, ExplicitGainDb: &gain, OutputMode: api.NormalisationCreateOutputModeSeparate,
			OutputGrantId: &grant, Backup: false, PreserveRelativeHierarchy: true, PreventClipping: &preventClipping,
		},
		"normalisation-item-grant": api.NormalisationItemResult{
			Kind: api.NormalisationItemResultKindNormalisationItemResult, GrantId: &grant,
			SourcePath: "/Users/fixture/Music/a.flac", OutputPath: "/Users/fixture/Export/a.flac", GainDb: gain,
		},
		"normalisation-item-track": api.NormalisationItemResult{
			Kind: api.NormalisationItemResultKindNormalisationItemResult, TrackId: &track,
			SourcePath: "/Users/fixture/Library/track_1.mp3", OutputPath: "/Users/fixture/Library/track_1.mp3", GainDb: gain,
		},
		"normalisation-preview-result": api.NormalisationPreviewResult{
			Kind:     api.NormalisationPreviewResultKindNormalisationPreviewResult,
			ItemsRef: api.PageRef{Resource: "/jobs/job_fixture/items", Cursor: "job_fixture", SnapshotRevision: "4"},
		},
		"normalisation-preview-item": api.NormalisationPreviewItemResult{
			Kind: api.NormalisationPreviewItemResultKindNormalisationPreviewItemResult, GrantId: &grant,
			SourcePath: "/Users/fixture/Music/a.flac", OutputPath: "/Users/fixture/Export/a.flac",
			MeasuredValue: gainPtr(-20), TruePeakDbtp: gainPtr(-2), PlannedGainDb: 6, AppliedGainDb: 2, Clips: true, ReencodesLossy: false,
		},
	}
	for name, value := range values {
		b, e := json.MarshalIndent(value, "", "  ")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join("../../api/fixtures", "p4-k5-"+name+".json"), append(b, '\n'), 0644); e != nil {
			t.Fatal(e)
		}
	}
}
