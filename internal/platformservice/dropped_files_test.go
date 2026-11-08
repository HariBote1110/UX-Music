package platformservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// Dropped paths follow the dialog rules: the host answers paths, Go mints and registers grants.
var droppedLocal = application.Caller{Principal: apicore.Principal{Kind: apicore.Local}, RequestID: "drop-request"}

func droppedCaller(id string) application.Caller { c := droppedLocal; c.RequestID = id; return c }

func dropped(paths ...string) api.GrantDroppedFilesRequest {
	return api.GrantDroppedFilesRequest{Body: api.DroppedFiles{Paths: paths}}
}

func droppedCode(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("error=%v, want %s", e, want)
	}
}

func droppedService() *Service { return New(Options{}) }

func grantCount(s *Service) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.grants)
}

func TestDroppedFilesMintResolvableGrants(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "track.flac")
	album := filepath.Join(dir, "album")
	if err := os.WriteFile(file, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(album, 0o755); err != nil {
		t.Fatal(err)
	}
	s := droppedService()
	v, e := s.GrantDroppedFiles(context.Background(), droppedCaller("drop-resolve"), dropped(file, album))
	if e != nil {
		t.Fatal(e)
	}
	if v.Status != "selected" || len(v.Grants) != 2 {
		t.Fatalf("selection=%+v", v)
	}
	want := []struct {
		path string
		kind api.FileGrantKind
	}{{file, "file"}, {album, "directory"}}
	for i, g := range v.Grants {
		paths, kind, err := s.ResolveGrant(context.Background(), droppedLocal, g.GrantId)
		if err != nil {
			t.Fatal(err)
		}
		if kind != want[i].kind || len(paths) != 1 || paths[0] != want[i].path {
			t.Fatalf("grant %d resolved to %v kind %s", i, paths, kind)
		}
		if g.Kind != want[i].kind {
			t.Fatalf("grant %d kind=%s", i, g.Kind)
		}
	}
	if v.Grants[0].GrantId == v.Grants[1].GrantId {
		t.Fatal("grant identifiers must differ")
	}
}

func TestDroppedFilesRejectBadInputAndMintNothing(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "track.flac")
	cases := []struct {
		name  string
		paths []string
	}{
		{"empty list", nil},
		{"relative", []string{"relative/track.flac"}},
		{"empty path", []string{""}},
		{"nul", []string{file + "\x00"}},
		{"duplicate", []string{file, file}},
		{"duplicate after clean", []string{file, file + "/."}},
		{"good then relative", []string{file, "relative/track.flac"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := droppedService()
			_, e := s.GrantDroppedFiles(context.Background(), droppedCaller("drop-bad-"+tc.name), dropped(tc.paths...))
			droppedCode(t, e, "invalid_request")
			if n := grantCount(s); n != 0 {
				t.Fatalf("minted %d grants for rejected input", n)
			}
		})
	}
}

func TestDroppedFilesMissingPathIsPreconditionFailed(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "track.flac")
	if err := os.WriteFile(present, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := droppedService()
	_, e := s.GrantDroppedFiles(context.Background(), droppedCaller("drop-missing"), dropped(present, filepath.Join(dir, "missing.flac")))
	droppedCode(t, e, "precondition_failed")
	if n := grantCount(s); n != 0 {
		t.Fatalf("minted %d grants for a missing path", n)
	}
}

func TestDroppedFilesDenyNonLocalPrincipal(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "track.flac")
	if err := os.WriteFile(file, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := droppedService()
	device := application.Caller{Principal: apicore.Principal{Kind: apicore.Device, DeviceID: "remote"}, RequestID: "drop-device"}
	_, e := s.GrantDroppedFiles(context.Background(), device, dropped(file))
	droppedCode(t, e, "permission_denied")
	if n := grantCount(s); n != 0 {
		t.Fatalf("minted %d grants for a non-local caller", n)
	}
}

func TestDroppedFilesReplayReturnsSameGrants(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "track.flac")
	if err := os.WriteFile(file, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := droppedService()
	first, e := s.GrantDroppedFiles(context.Background(), droppedCaller("drop-replay"), dropped(file))
	if e != nil {
		t.Fatal(e)
	}
	again, e := s.GrantDroppedFiles(context.Background(), droppedCaller("drop-replay"), dropped(file))
	if e != nil {
		t.Fatal(e)
	}
	if len(first.Grants) != 1 || len(again.Grants) != 1 || first.Grants[0].GrantId != again.Grants[0].GrantId {
		t.Fatalf("first=%+v again=%+v", first, again)
	}
	if n := grantCount(s); n != 1 {
		t.Fatalf("replay minted %d grants in total", n)
	}
	_, e = s.GrantDroppedFiles(context.Background(), droppedCaller("drop-replay"), dropped(dir))
	droppedCode(t, e, "precondition_failed")
}
