package contracttest

import (
	"context"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/discservice"
	"ux-music-sidecar/internal/mtpservice"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/platformservice"
)

type emptyMTP struct{ mtpservice.MtpBackend }

func (emptyMTP) Devices(context.Context) ([]api.MtpDevice, error) { return []api.MtpDevice{}, nil }

type emptyDiscs struct{ discservice.DiscBackend }

func (emptyDiscs) List(context.Context) ([]discservice.Drive, error) {
	return []discservice.Drive{}, nil
}

type emptyDiscovery struct{}

func (emptyDiscovery) Discover(context.Context, time.Duration) ([]deviceservice.Host, error) {
	return []deviceservice.Host{}, nil
}

type emptyInterfaces struct{}

func (emptyInterfaces) List(context.Context) ([]api.NetworkInterface, error) {
	return []api.NetworkInterface{}, nil
}

type absentDependencies struct{}

func (absentDependencies) Probe(context.Context, string) (platformservice.DependencyInfo, error) {
	return platformservice.DependencyInfo{Problem: "missing"}, nil
}
func phase3TestOptions(o phase3adapters.Options) phase3adapters.Options {
	if o.MTPBackend == nil {
		o.MTPBackend = emptyMTP{}
	}
	if o.DiscDrive == nil {
		o.DiscDrive = emptyDiscs{}
	}
	if o.DiscMetadata == nil {
		o.DiscMetadata = []discservice.MetadataSource{}
	}
	if o.Discoverer == nil {
		o.Discoverer = emptyDiscovery{}
	}
	if o.Interfaces == nil {
		o.Interfaces = emptyInterfaces{}
	}
	if o.Dependencies == nil {
		o.Dependencies = absentDependencies{}
	}
	return o
}
