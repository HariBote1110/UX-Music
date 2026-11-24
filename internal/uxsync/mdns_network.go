package uxsync

import (
	"strings"
	"sync"

	"github.com/grandcat/zeroconf"
)

type MDNSAdvertisement struct {
	server *zeroconf.Server
	once   sync.Once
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
	if a == nil {
		return
	}
	// zeroconf's Server.Shutdown closes its shutdown channel, so a second
	// (or concurrent) call panics; shut down at most once.
	a.once.Do(func() {
		if a.server != nil {
			a.server.Shutdown()
		}
	})
}
