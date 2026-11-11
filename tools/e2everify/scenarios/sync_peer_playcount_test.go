package scenarios

import "testing"

func TestPlayCountIn(t *testing.T) {
	page := map[string]any{"items": []any{
		map[string]any{"id": "trk_a", "statistics": map[string]any{"playCount": "4"}},
		map[string]any{"id": "trk_b", "statistics": map[string]any{"playCount": "0"}},
		map[string]any{"id": "trk_c"},
		map[string]any{"id": "trk_d", "statistics": map[string]any{"playCount": "x"}},
	}}
	cases := []struct {
		name string
		page map[string]any
		id   string
		want int
	}{
		{"reads the count of a listed track", page, "trk_a", 4},
		{"reads zero", page, "trk_b", 0},
		{"absent track gives -1", page, "trk_missing", -1},
		{"track without statistics gives -1", page, "trk_c", -1},
		{"non-numeric count gives -1", page, "trk_d", -1},
		{"nil page gives -1", nil, "trk_a", -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := playCountIn(tc.page, tc.id); got != tc.want {
				t.Fatalf("playCountIn(%q) = %d, want %d", tc.id, got, tc.want)
			}
		})
	}
}
