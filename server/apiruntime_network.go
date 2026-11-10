package server

import (
	"context"
	"fmt"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/phase3adapters"
)

// lanNetworkProbe reports the network state of this running process: the LAN
// listener it owns (port and IPv4 addresses) and whether it is listening at all.
// It reads the live LAN server state on every call, because the listener starts
// after the runtime is constructed and the port may hop. While not listening
// (bind failure or UXM_NETWORK_ISOLATED=1) it reports no addresses and port 0.
type lanNetworkProbe struct{}

func (lanNetworkProbe) Status(ctx context.Context) (api.NetworkStatus, error) {
	if err := ctx.Err(); err != nil {
		return api.NetworkStatus{}, err
	}
	out := api.NetworkStatus{Addresses: []string{}, TlsRequired: true}
	status := GetLANServerStatus()
	if !status.Listening {
		return out, nil
	}
	out.Port = status.Port
	if addresses := lanIPv4Addresses(); addresses != nil {
		out.Addresses = addresses
	}
	if status.Hopped {
		reason := fmt.Sprintf("preferred port %d was unavailable", status.PreferredPort)
		out.PortMoveReason = &reason
	}
	return out, nil
}

// withLiveNetwork wires the GUI and headless runtimes to this process's own LAN
// state. Interfaces defaults to the system lister, because DeviceService reads
// it whenever a network probe is present.
func withLiveNetwork(o *phase3adapters.Options) {
	o.Network = lanNetworkProbe{}
	if o.Interfaces == nil {
		o.Interfaces = deviceservice.SystemInterfaces{}
	}
}
