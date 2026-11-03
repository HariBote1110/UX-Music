package platformservice

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// ExternalTools returns an owned list of tools used by the legacy platform paths.
func ExternalTools() []string {
	return []string{"ffmpeg", "ffprobe", "cdparanoia", "cd-paranoia", "drutil", "dns-sd", "launchctl", "ps", "cp"}
}
func (s *Service) GetDependencies(ctx context.Context, c application.Caller, _ api.GetDependenciesRequest) (api.DependencyStatus, error) {
	out := api.DependencyStatus{Dependencies: []api.Dependency{}}
	if e := local(c); e != nil {
		return out, e
	}
	for _, name := range ExternalTools() {
		info, err := s.options.Dependencies.Probe(ctx, name)
		entry := api.Dependency{Name: name, Available: info.Available}
		problem := info.Problem
		if problem == "" && err != nil {
			switch {
			case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
				problem = "notFound"
			case errors.Is(err, os.ErrPermission):
				problem = "notExecutable"
			default:
				problem = "probeFailed"
			}
		}
		switch problem {
		case "notFound", "notExecutable", "versionUnsupported", "probeFailed":
			entry.Problem = &problem
		case "":
		default:
			problem = "probeFailed"
			entry.Problem = &problem
		}

		if info.Version != "" && entry.Problem == nil {
			v := info.Version
			entry.Version = &v
		}
		out.Dependencies = append(out.Dependencies, entry)
	}
	return out, nil
}

type runtimeSection = struct {
	GoHeapAllocBytes  *api.ByteSize `json:"goHeapAllocBytes,omitempty"`
	GoSysBytes        *api.ByteSize `json:"goSysBytes,omitempty"`
	GoroutineCount    *int          `json:"goroutineCount,omitempty"`
	LibraryTrackCount *int          `json:"libraryTrackCount,omitempty"`
	RssBytes          *api.ByteSize `json:"rssBytes,omitempty"`
	SampledAt         *time.Time    `json:"sampledAt,omitempty"`
}

func (s *Service) GetDiagnostics(ctx context.Context, c application.Caller, r api.GetDiagnosticsRequest) (api.DiagnosticSnapshot, error) {
	out := api.DiagnosticSnapshot{MemoryBytes: "0"}
	if e := local(c); e != nil {
		return out, e
	}
	if r.Query != nil && (r.Query.Cursor != nil || r.Query.Filter != nil || r.Query.Limit != nil || r.Query.Sort != nil) {
		return out, apicore.InvalidRequest()
	}
	missing := []string{}
	var count *int
	if s.options.Repository != nil {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e == nil {
			if r.Query != nil && r.Query.SnapshotRevision != nil && *r.Query.SnapshotRevision != snap.Revision() {
				snap.Close()
				return out, apicore.PreconditionFailed()
			}
			n, e := trackCount(snap)
			snap.Close()
			if e == nil {
				count = &n
			}
		}
	}
	if count == nil {
		missing = append(missing, "runtime.libraryTrackCount")
	}
	sample, e := s.options.Runtime.Sample(ctx)
	if e != nil {
		missing = append(missing, "runtime", "cpuPercent", "memoryBytes")
	} else {
		heap, sys := strconv.FormatUint(sample.GoHeapAllocBytes, 10), strconv.FormatUint(sample.GoSysBytes, 10)
		now := s.options.Clock().UTC()
		out.Runtime = &runtimeSection{GoHeapAllocBytes: &heap, GoSysBytes: &sys, GoroutineCount: &sample.GoroutineCount, LibraryTrackCount: count, SampledAt: &now}
		if sample.RSSBytes != nil {
			rss := strconv.FormatUint(*sample.RSSBytes, 10)
			out.Runtime.RssBytes = &rss
			out.MemoryBytes = rss
		} else {
			missing = append(missing, "runtime.rssBytes", "memoryBytes")
		}
		if sample.CPUPercent != nil {
			out.CpuPercent = *sample.CPUPercent
		} else {
			missing = append(missing, "cpuPercent")
		}
	}
	if s.options.Playback != nil {
		sample, e := s.options.Playback.PlaybackGainDiagnostics(ctx, c)
		if e == nil {
			out.Playback = &sample
		} else {
			missing = append(missing, "playback")
		}
	} else {
		missing = append(missing, "playback")
	}
	if out.Playback != nil {
		if out.Playback.NormalisationGainDb == nil {
			missing = append(missing, "playback.normalisationGainDb")
		}
		if out.Playback.LiveCorrectionGainLinear == nil {
			missing = append(missing, "playback.liveCorrectionGainLinear")
		}
	}
	if s.options.Visualisation != nil {
		frame, e := s.options.Visualisation.Frame(ctx, c, api.GetVisualisationRequest{})
		if e == nil {
			out.Rms = frame.Rms
		} else {
			missing = append(missing, "rms")
		}
	} else {
		missing = append(missing, "rms")
	}
	if len(missing) > 0 {
		out.UnavailableSources = &missing
	}
	return out, nil
}
func trackCount(s repository.Snapshot) (int, error) {
	count := 0
	after := ""
	for {
		items, next := s.List(storage.Tracks, repository.ListOptions{After: after, Limit: 200})
		if e := s.Err(); e != nil {
			return 0, e
		}
		count += len(items)
		if next == "" {
			return count, nil
		}
		after = next
	}
}
func (s *Service) GetVisualisation(ctx context.Context, c application.Caller, r api.GetVisualisationRequest) (api.VisualisationFrame, error) {
	var zero api.VisualisationFrame
	if e := local(c); e != nil {
		return zero, e
	}
	if s.options.Headless || s.options.Visualisation == nil {
		return zero, apicore.CapabilityUnavailable()
	}
	out, e := s.options.Visualisation.Frame(ctx, c, r)
	if e != nil {
		return zero, apicore.CapabilityUnavailable()
	}
	out.Fft = append([]float64{}, out.Fft...)
	return out, nil
}
func (s *Service) GetLocalInstanceStatus(ctx context.Context, c application.Caller, _ api.GetLocalInstanceStatusRequest) (api.LocalInstanceStatus, error) {
	var zero api.LocalInstanceStatus
	if e := local(c); e != nil {
		return zero, e
	}
	if s.options.Instance == nil || s.options.Repository == nil {
		return zero, apicore.CapabilityUnavailable()
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return zero, failure(e)
	}
	revision := snap.Revision()
	e = snap.Err()
	snap.Close()
	if e != nil {
		return zero, failure(e)
	}
	out, e := s.options.Instance.Status(ctx)
	if e != nil {
		return zero, failure(e)
	}
	out.RepositoryRevision = revision
	return out, nil
}
