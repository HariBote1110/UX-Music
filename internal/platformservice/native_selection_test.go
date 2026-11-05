package platformservice_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	p "ux-music-sidecar/internal/platformservice"
)

// Native presenters answer with host paths; the platform service alone mints grants.
func nativeService(t *testing.T, paths []string, err error) *p.Service {
	t.Helper()
	return p.New(p.Options{Repository: repo(t), Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) { return paths, err })})
}

func TestNativeSelectionRejectsBadPaths(t *testing.T) {
	dir := t.TempDir()
	abs := filepath.Join(dir, "track.flac")
	cases := []struct {
		name  string
		kind  string
		paths []string
	}{
		{"relative", "file", []string{"relative/track.flac"}},
		{"empty", "file", []string{""}},
		{"nul", "file", []string{abs + "\x00"}},
		{"two for file", "file", []string{abs, filepath.Join(dir, "other.flac")}},
		{"two for folder", "folder", []string{dir, filepath.Join(dir, "sub")}},
		{"relative in files", "files", []string{abs, "relative/other.flac"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := nativeService(t, tc.paths, nil)
			_, e := s.SelectLocalFiles(context.Background(), local, selection(tc.kind))
			code(t, e, "invalid_request")
		})
	}
}

func TestNativeSelectionCancelledCreatesNoGrant(t *testing.T) {
	s := nativeService(t, nil, nil)
	v := selected(t, s, local, "file")
	if v.Status != "cancelled" || len(v.Grants) != 0 {
		t.Fatalf("selection=%+v", v)
	}
}

func TestNativeAnswerAfterTimeoutCreatesNoGrant(t *testing.T) {
	dir := t.TempDir()
	s := p.New(p.Options{Repository: repo(t), Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) {
		time.Sleep(50 * time.Millisecond)
		return []string{filepath.Join(dir, "late.flac")}, nil
	})})
	r := selection("file")
	ms := 1
	r.Body.TimeoutMilliseconds = &ms
	v, e := s.SelectLocalFiles(context.Background(), local, r)
	if e != nil {
		t.Fatal(e)
	}
	if v.Status != "timedOut" || len(v.Grants) != 0 {
		t.Fatalf("selection=%+v", v)
	}
}

func TestNativeAnswerAfterCallerCancellationCreatesNoGrant(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	s := p.New(p.Options{Repository: repo(t), Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) {
		close(entered)
		time.Sleep(20 * time.Millisecond)
		return []string{filepath.Join(dir, "late.flac")}, nil
	})})
	go func() { <-entered; cancel() }()
	v, e := s.SelectLocalFiles(ctx, local, selection("file"))
	if e != nil {
		t.Fatal(e)
	}
	if v.Status != "cancelled" || len(v.Grants) != 0 {
		t.Fatalf("selection=%+v", v)
	}
}
