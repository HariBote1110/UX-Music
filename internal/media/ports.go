package media

import (
	"context"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// OperationAvailability keeps deferred cache jobs out of advertised capabilities.
func (s *Service) OperationAvailability(operation string) (bool, string) {
	switch operation {
	case "resolveMedia", "inspectMedia", "readMedia":
		return true, ""
	default:
		return false, "missingService"
	}
}
func (s *Service) DownloadTracks(context.Context, application.Caller, api.DownloadTracksRequest) (api.Job, error) {
	return api.Job{}, apicore.CapabilityUnavailable()
}
func (s *Service) EvictCache(context.Context, application.Caller, api.EvictCacheRequest) (api.Job, error) {
	return api.Job{}, apicore.CapabilityUnavailable()
}

var _ application.MediaService = (*Service)(nil)
