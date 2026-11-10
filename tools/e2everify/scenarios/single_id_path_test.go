package scenarios

import "testing"

func TestSingleIDPathAcceptsOnePlaceholderAtAnyDepth(t *testing.T) {
	cases := []struct {
		path, name, collection string
	}{
		{"/v1/tracks/{id}", "id", "tracks"},
		{"/v1/sync/snapshots/{id}", "id", "sync/snapshots"},
		{"/v1/library/tracks/{id}/cover", "id", "library/tracks"},
	}
	for _, c := range cases {
		name, collection, ok := singleIDPath(c.path)
		if !ok {
			t.Errorf("singleIDPath(%q) rejected a path with exactly one parameter", c.path)
			continue
		}
		if name != c.name || collection != c.collection {
			t.Errorf("singleIDPath(%q) = (%q, %q), want (%q, %q)", c.path, name, collection, c.name, c.collection)
		}
	}
}

func TestSingleIDPathRejectsMultipleParameters(t *testing.T) {
	for _, path := range []string{"/v1/tracks/{id}/albums/{albumId}", "/v1/tracks/{id}/{x}"} {
		if _, _, ok := singleIDPath(path); ok {
			t.Errorf("singleIDPath(%q) accepted a path with two parameters", path)
		}
	}
}
