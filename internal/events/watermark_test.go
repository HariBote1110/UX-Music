package events

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"ux-music-sidecar/internal/repository"
)

func TestChangeLogWatermarkAndSameCommitReplay(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	b := broker(t, Options{ChangeLogWatermark: true})
	if err := b.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	_, err = repo.Commit(background, repository.CommitRequest{ChangeLog: []repository.ChangeLogEntry{{Collection: "private", ID: "a"}, {Collection: "private", ID: "b"}}})
	if err != nil {
		t.Fatal(err)
	}
	if b.Watermark() != "2" {
		t.Fatalf("watermark=%s", b.Watermark())
	}
	s := subscribe(t, b, request())
	for range 2 {
		if err := b.Publish(background, library()); err != nil {
			t.Fatal(err)
		}
	}
	f, err := s.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.Envelope.Sequence != "2" || b.Watermark() != "2" {
		t.Fatalf("frame=%s watermark=%s", f.Envelope.Sequence, b.Watermark())
	}
	q := request()
	q.After = s.Cursor()
	replay := subscribe(t, b, q)
	f, err = replay.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.Envelope.Sequence != "2" {
		t.Fatal(f.Envelope.Sequence)
	}
	b.Close()
	again := broker(t, Options{ChangeLogWatermark: true})
	if err := again.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	if again.Watermark() != "2" {
		t.Fatal(again.Watermark())
	}
}

func TestDirectiveReplayDoesNotRegressChangeLogWatermark(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	b := broker(t, Options{ChangeLogWatermark: true})
	if err := b.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	commit := func() {
		if _, err := repo.Commit(background, repository.CommitRequest{ChangeLog: []repository.ChangeLogEntry{{Collection: "public", ID: "a"}}}); err != nil {
			t.Fatal(err)
		}
	}
	commit()
	publish(t, b, directive("old"))
	commit()
	publish(t, b, library())
	q := request()
	q.Topics = []string{"engine", "library"}
	q.EngineInstanceID = "engine-a"
	s := subscribe(t, b, q)
	cursor := s.Cursor()
	s.Close()
	q.After = cursor
	replay := subscribe(t, b, q)
	f := next(t, replay)
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(*f.Envelope.Cursor, ".")[0])
	if err != nil {
		t.Fatal(err)
	}
	var c cursorData
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Sequence != "2" || b.Watermark() != "2" {
		t.Fatalf("cursor=%s watermark=%s", c.Sequence, b.Watermark())
	}
}
