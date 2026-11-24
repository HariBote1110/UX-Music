package discservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/pkg/cdrip"
)

// RipperBackend wraps the legacy single-drive ripping core. Probe may supply
// exact TOC offsets and CD-Text from the host; GetTrackList only exposes lengths.
// A backend instance must not share its Ripper with legacy App operations.
type RipperBackend struct {
	Ripper *cdrip.Ripper
	Probe  func(context.Context) ([]Drive, error)
	mu     sync.Mutex
}

func (b *RipperBackend) List(ctx context.Context) ([]Drive, error) {
	if e := ctx.Err(); e != nil {
		return nil, failure(e)
	}
	if b.Probe == nil && b.Ripper == nil {
		return nil, apicore.DependencyUnavailable()
	}
	// Reading the drive must not race a rip or eject on the single-drive
	// core. Unlike RipTrack/Eject this never blocks: a busy drive is
	// reported, mirroring what the legacy core itself returns.
	if !b.mu.TryLock() {
		return nil, failure(cdrip.ErrDriveBusy)
	}
	defer b.mu.Unlock()
	if b.Probe != nil {
		drives, e := b.Probe(ctx)
		if e != nil {
			return nil, e
		}
		// The backend can only operate one drive, under the ID "default";
		// align a lone probed drive with it so it stays rippable.
		if len(drives) == 1 && drives[0].ID != "default" {
			drives[0].ID = "default"
		}
		return drives, nil
	}
	tracks, e := b.Ripper.GetTrackList()
	if errors.Is(e, cdrip.ErrNoDisc) {
		return []Drive{}, nil
	}
	if e != nil {
		return nil, failure(e)
	}
	if len(tracks) == 0 {
		return []Drive{}, nil
	}
	d := Drive{ID: "default", TOC: cdrip.TOC{Tracks: []cdrip.TOCTrack{}}}
	for _, t := range tracks {
		d.TOC.Tracks = append(d.TOC.Tracks, cdrip.TOCTrack{Number: t.Number, StartLBA: d.TOC.LeadOutLBA, Length: t.Sectors, Audio: true})
		d.TOC.LeadOutLBA += t.Sectors
	}
	return []Drive{d}, nil
}
func (b *RipperBackend) RipTrack(ctx context.Context, id string, t cdrip.Track, mode api.DiscRipCreateMode, enc api.DiscEncoding, destination string) error {
	if b.Ripper == nil {
		return apicore.DependencyUnavailable()
	}
	if id != "default" {
		return apicore.CapabilityUnavailable()
	}
	// Validate the request before staging anything or reserving the drive.
	legacyMode := "paranoia"
	if mode == "burst" {
		legacyMode = "burst"
	} else if mode != "secure" {
		return apicore.InvalidRequest()
	}
	bitrate := "320k"
	if enc.BitrateKbps != nil {
		if *enc.BitrateKbps <= 0 {
			return apicore.InvalidRequest()
		}
		bitrate = strconv.Itoa(*enc.BitrateKbps) + "k"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	staging, e := os.MkdirTemp(filepath.Dir(destination), ".disc-staging-*")
	if e != nil {
		return failure(e)
	}
	defer os.RemoveAll(staging)
	reserved, release, e := b.Ripper.BeginRip()
	if e != nil {
		return apicore.ResourceBusy()
	}
	defer release()
	combined, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(reserved, cancel)
	defer stop()
	ctx = combined
	result := b.Ripper.RipContext(ctx, []cdrip.Track{t}, cdrip.RipOptions{Mode: legacyMode, Format: string(enc.Format), Bitrate: bitrate}, staging, nil)
	if result.Cancelled {
		return apicore.Cancelled()
	}
	if len(result.Failed) > 0 || len(result.Paths) != 1 {
		return apicore.DependencyUnavailable()
	}
	if e = ctx.Err(); e != nil {
		return failure(e)
	}
	return failure(os.Rename(result.Paths[0], destination))
}
func (b *RipperBackend) Eject(ctx context.Context, id string) error {
	if b.Ripper == nil {
		return apicore.DependencyUnavailable()
	}
	if id != "default" {
		return apicore.CapabilityUnavailable()
	}
	if e := ctx.Err(); e != nil {
		return failure(e)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return failure(b.Ripper.Eject())
}

var _ DiscBackend = (*RipperBackend)(nil)
