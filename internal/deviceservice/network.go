package deviceservice

import (
	"context"
	"encoding/json"
	"net"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type TLSIdentity interface{ SPKIFingerprint() string }
type InterfaceLister interface {
	List(context.Context) ([]api.NetworkInterface, error)
}
type SystemInterfaces struct{}

func (SystemInterfaces) List(ctx context.Context) ([]api.NetworkInterface, error) {
	interfaces, e := net.Interfaces()
	if e != nil {
		return nil, e
	}
	out := []api.NetworkInterface{}
	for _, i := range interfaces {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, e := i.Addrs()
		if e != nil {
			return nil, e
		}
		v := api.NetworkInterface{Name: i.Name, Addresses: []string{}}
		for _, a := range addresses {
			v.Addresses = append(v.Addresses, a.String())
		}
		out = append(out, v)
	}
	return out, nil
}
func (s *Service) networkPeers(snap repository.Snapshot) ([]api.NetworkPeer, error) {
	out := []api.NetworkPeer{}
	after := ""
	now := s.options.Clock()
	for {
		entries, more := snap.List(storage.PeerAuthorisations, repository.ListOptions{After: after, Limit: 200})
		if snap.Err() != nil {
			return nil, failure(snap.Err())
		}
		for _, entry := range entries {
			var p api.PeerAuthorisationRecord
			if json.Unmarshal(entry.Value, &p) != nil {
				return nil, apicore.InternalError()
			}
			if p.Reachability.SpkiFingerprint == nil {
				continue
			}
			v := api.NetworkPeer{DeviceId: p.DeviceId, Addresses: append([]string{}, p.Reachability.Addresses...), SpkiFingerprint: *p.Reachability.SpkiFingerprint, LastSeenAt: p.Reachability.LastSeenAt}
			if v.LastSeenAt != nil {
				age := now.Sub(*v.LastSeenAt)
				v.Reachable = age >= 0 && age < 10*time.Minute
			}
			s.memoryMu.Lock()
			for _, m := range s.memory {
				age := now.Sub(m.at)
				if m.host.DeviceID == p.DeviceId && m.host.Fingerprint == v.SpkiFingerprint && age >= 0 && age < 10*time.Minute {
					v.Reachable = true
				}
			}
			s.memoryMu.Unlock()
			out = append(out, v)
		}
		if more == "" {
			break
		}
		after = entries[len(entries)-1].ID
	}
	return out, nil
}
