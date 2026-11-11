package uxsync

import (
	"strings"

	"github.com/grandcat/zeroconf"
)

type MDNSAdvertisement struct {
	server *zeroconf.Server
}

func AdvertiseMDNS(info MDNSAdvertiseInfo, port int) (*MDNSAdvertisement, error) {
	instance := strings.TrimSpace(info.DisplayName)
	if instance == "" {
		instance = "UX Music"
	}
	server, err := zeroconf.Register(
		instance,
		MDNSServiceType,
		MDNSDomain,
		port,
		BuildMDNSText(info),
		nil,
	)
	if err != nil {
		return nil, err
	}
	return &MDNSAdvertisement{server: server}, nil
}

func (a *MDNSAdvertisement) Shutdown() {
	if a == nil || a.server == nil {
		return
	}
	a.server.Shutdown()
}
