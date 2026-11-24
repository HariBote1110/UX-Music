package deviceservice

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type runnerFunc func(context.Context, jobs.JobHandle) error

func (f runnerFunc) Run(c context.Context, h jobs.JobHandle) error { return f(c, h) }

// The receipt binds acceptance to the principal and request. The corresponding
// JobDefinition carries the receipt key, never the pairing secret.
func (s *Service) accept(ctx context.Context, c application.Caller, op string, input any, kind string, check func() error, run func(string) jobs.Runner) (api.Job, error) {
	var zero api.Job
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if s.options.Jobs == nil {
		return zero, apicore.DependencyUnavailable()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := receiptKey(c)
	hash := digest([]any{op, input})
	owner := c.Principal
	if owner.Kind == apicore.Local {
		owner.DeviceID = s.options.HostDeviceID()
		if s.validate("DeviceId", owner.DeviceID) != nil {
			return zero, apicore.DependencyUnavailable()
		}
	}
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		saved, found := snap.Receipt(key)
		if e = snap.Err(); e != nil {
			snap.Close()
			return zero, failure(e)
		}
		if found {
			var r receipt
			if json.Unmarshal(saved.Response, &r) != nil {
				snap.Close()
				return zero, apicore.InternalError()
			}
			if r.Hash != hash {
				snap.Close()
				return zero, apicore.PreconditionFailed()
			}
			j, e := acceptedJob(snap, key)
			snap.Close()
			if e == nil {
				// The accept commit is durable before Start runs, so a Start
				// failure strands the job in queued and this replay is the
				// only path that ever sees it again. Start refuses jobs that
				// are not queued, so retrying it here cannot double-run a
				// live job. The check only rebuilds runner inputs (such as
				// the pairing target); if it no longer succeeds, the job is
				// left queued rather than failed by a stale runner.
				if check == nil || check() == nil {
					_ = s.options.Jobs.Start(j.JobId, run(j.JobId))
				}
			}
			return j, e
		}
		rev := snap.Revision()
		snap.Close()
		if check != nil {
			if e = check(); e != nil {
				return zero, e
			}
		}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: raw(map[string]string{"receiptKey": key}), ResultKind: kind}, jobs.CommitExtras{ExpectedRevision: &rev, Receipt: &repository.Receipt{Key: key, Response: raw(receipt{Hash: hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return zero, failure(e)
		}
		if e = s.options.Jobs.Start(j.JobId, run(j.JobId)); e != nil {
			return j, failure(e)
		}
		return j, nil
	}
	return zero, apicore.ResourceBusy()
}
func acceptedJob(snap repository.Snapshot, key string) (api.Job, error) {
	after := ""
	for {
		entities, more := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
		if snap.Err() != nil {
			return api.Job{}, failure(snap.Err())
		}
		for _, entity := range entities {
			var d api.JobDefinition
			if json.Unmarshal(entity.Value, &d) != nil {
				return api.Job{}, apicore.InternalError()
			}
			var input struct {
				ReceiptKey string `json:"receiptKey"`
			}
			b := raw(d.Input)
			if json.Unmarshal(b, &input) != nil || input.ReceiptKey != key {
				continue
			}
			record, ok := snap.Job(d.JobId)
			var j api.Job
			if !ok || json.Unmarshal(record.Value, &j) != nil {
				return j, apicore.InternalError()
			}
			return api.Job{JobId: j.JobId, OperationId: j.OperationId, OwnerDeviceId: j.OwnerDeviceId, Status: "queued", Revision: "1", Progress: api.JobProgress{Stage: "queued"}, ResumeCapability: "none", ResultKind: j.ResultKind}, failure(snap.Err())
		}
		if more == "" {
			return api.Job{}, apicore.InternalError()
		}
		after = more
	}
}
func (s *Service) DiscoverDevices(ctx context.Context, c application.Caller, r api.DiscoverDevicesRequest) (api.Job, error) {
	if e := local(c); e != nil {
		return api.Job{}, e
	}
	if e := s.validate("DiscoverDevicesRequest", r); e != nil {
		return api.Job{}, e
	}
	if s.options.Discoverer == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	timeout := 5 * time.Second
	if r.Body.TimeoutMilliseconds != nil {
		timeout = time.Duration(*r.Body.TimeoutMilliseconds) * time.Millisecond
	}
	return s.accept(ctx, c, "discoverDevices", r, "discoveryResult", nil, func(id string) jobs.Runner {
		return runnerFunc(func(ctx context.Context, h jobs.JobHandle) error {
			browse, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			hosts, e := s.options.Discoverer.Discover(browse, timeout)
			if e != nil && !(errors.Is(e, context.DeadlineExceeded) && ctx.Err() == nil) {
				return failure(e)
			}
			if ctx.Err() != nil {
				return failure(ctx.Err())
			}
			snap, e := s.options.Repository.Snapshot(ctx)
			if e != nil {
				return failure(e)
			}
			pins := map[string]string{}
			after := ""
			for {
				entries, more := snap.List(storage.PeerAuthorisations, repository.ListOptions{After: after, Limit: 200})
				for _, entry := range entries {
					var p api.PeerAuthorisationRecord
					if json.Unmarshal(entry.Value, &p) != nil {
						snap.Close()
						return apicore.InternalError()
					}
					if p.Reachability.SpkiFingerprint != nil {
						pins[p.DeviceId] = *p.Reachability.SpkiFingerprint
					}
				}
				if more == "" {
					break
				}
				after = entries[len(entries)-1].ID
			}
			err := snap.Err()
			snap.Close()
			if err != nil {
				return failure(err)
			}
			seen := map[string]bool{}
			items := []api.JobItem{}
			for _, host := range hosts {
				if host.DeviceID == s.options.HostDeviceID() || seen[host.DeviceID] {
					continue
				}
				candidate := api.DeviceCandidate{DeviceId: host.DeviceID, DisplayName: host.DisplayName, Roles: []api.DeviceCandidateRoles{}}
				for _, role := range host.Roles {
					// A peer's mDNS text may carry roles outside the contract (for example the
					// advertiser's own names); they are dropped so one such peer cannot fail the job.
					if contractCandidateRole(role) {
						candidate.Roles = append(candidate.Roles, api.DeviceCandidateRoles(role))
					}
				}
				if e = s.validate("DeviceCandidate", candidate); e != nil {
					return e
				}
				if _, e = normalAddress(host.Address); e != nil {
					return e
				}
				seen[host.DeviceID] = true
				if pin := pins[host.DeviceID]; pin != "" && host.Fingerprint != "" && pin != host.Fingerprint {
					problem := apicore.PreconditionFailed().ErrorDTO()
					items = append(items, api.JobItem{ItemId: host.DeviceID, Status: "failed", Error: &problem})
					s.memoryMu.Lock()
					delete(s.memory, host.Address)
					s.memoryMu.Unlock()
					continue
				}
				if e = s.observePeer(ctx, host); e != nil {
					return e
				}
				s.remember(host)
				var result api.JobItemResult
				if e = result.FromDiscoveryItemResult(api.DiscoveryItemResult{Kind: "discoveryItemResult", Candidate: candidate}); e != nil {
					return failure(e)
				}
				items = append(items, api.JobItem{ItemId: host.DeviceID, Status: "succeeded", Result: &result})
			}
			for start := 0; start < len(items); start += 200 {
				if e = s.commitItems(ctx, id, start, items[start:min(start+200, len(items))], nil); e != nil {
					return e
				}
			}
			var result api.JobResult
			e = result.FromDiscoveryResult(api.DiscoveryResult{Kind: "discoveryResult", CandidatesPageRef: api.PageRef{Resource: "/jobs/" + id + "/items", Cursor: id, SnapshotRevision: "1"}})
			if e != nil {
				return failure(e)
			}
			return failure(h.SetResult(ctx, result))
		})
	})
}
func normalAddress(address string) (string, error) {
	if strings.ContainsAny(address, "/?#@\\") || strings.Contains(address, "://") {
		return "", apicore.InvalidRequest()
	}
	host, port, e := net.SplitHostPort(address)
	if e != nil || host == "" {
		return "", apicore.InvalidRequest()
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return "", apicore.InvalidRequest()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, e := netip.ParseAddr(host); e == nil {
		host = ip.Unmap().String()
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}
func (s *Service) remember(h Host) {
	s.memoryMu.Lock()
	defer s.memoryMu.Unlock()
	now := s.options.Clock()
	for key, v := range s.memory {
		if !now.Before(v.at.Add(10 * time.Minute)) {
			delete(s.memory, key)
		}
	}
	h.Address, _ = normalAddress(h.Address)
	s.memory[h.Address] = remembered{h, now}
}
func (s *Service) target(address string) (Host, error) {
	address, e := normalAddress(address)
	if e != nil {
		return Host{}, e
	}
	s.memoryMu.Lock()
	v, ok := s.memory[address]
	if ok && !s.options.Clock().Before(v.at.Add(10*time.Minute)) {
		delete(s.memory, address)
		ok = false
	}
	s.memoryMu.Unlock()
	if ok {
		return v.host, nil
	}
	host, _, _ := net.SplitHostPort(address)
	ip, e := netip.ParseAddr(host)
	if e != nil {
		return Host{}, apicore.InvalidRequest()
	}
	ip = ip.Unmap()
	if !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLoopback() {
		return Host{}, apicore.InvalidRequest()
	}
	return Host{Address: address}, nil
}
func (s *Service) PairPeer(ctx context.Context, c application.Caller, r api.PairPeerRequest) (api.Job, error) {
	if e := local(c); e != nil {
		return api.Job{}, e
	}
	if e := s.validate("PairPeerRequest", r); e != nil {
		return api.Job{}, e
	}
	if s.options.Peers == nil || s.options.Secrets == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	var host Host
	return s.accept(ctx, c, "pairPeer", r, "peerPairingResult", func() error {
		var e error
		host, e = s.target(r.Body.Address)
		return e
	}, func(id string) jobs.Runner {
		return runnerFunc(func(ctx context.Context, h jobs.JobHandle) error {
			pin, e := s.options.Peers.Fingerprint(ctx, host.Address)
			if e != nil {
				return failure(e)
			}
			if pin != r.Body.SpkiFingerprint || host.Fingerprint != "" && pin != host.Fingerprint {
				return apicore.PreconditionFailed()
			}
			token, e := s.random(32)
			if e != nil {
				return e
			}
			nonce, e := s.random(32)
			if e != nil {
				return e
			}
			replacement := base64.RawURLEncoding.EncodeToString(token)
			redeem := api.PairingRedeem{InvitationId: r.Body.InvitationId, Secret: r.Body.Secret, Nonce: base64.RawURLEncoding.EncodeToString(nonce), ReplacementToken: replacement, Candidate: api.DeviceCandidate{DeviceId: s.options.HostDeviceID(), DisplayName: "UX Music", Roles: []api.DeviceCandidateRoles{"host", "syncPeer"}}}
			peer, e := s.options.Peers.Redeem(ctx, host.Address, pin, redeem)
			if e != nil {
				return failure(e)
			}
			if s.validate("Identity", peer.Identity) != nil || s.validate("DeviceCredential", peer.Credential) != nil {
				return apicore.DependencyUnavailable()
			}
			if peer.Identity.DeviceId == s.options.HostDeviceID() || host.DeviceID != "" && peer.Identity.DeviceId != host.DeviceID {
				return apicore.PreconditionFailed()
			}
			if peer.Credential.DeviceId != s.options.HostDeviceID() {
				return apicore.PreconditionFailed()
			}
			if e = s.validate("DeviceId", peer.Identity.DeviceId); e != nil {
				return apicore.PreconditionFailed()
			}
			ref := "peer_" + digest([]string{id, peer.Identity.DeviceId})[:40]
			if e = s.options.Secrets.Put(ref, []byte(replacement)); e != nil {
				return failure(e)
			}
			// Keep the secret if durability becomes uncertain: a committed
			// credential must never point at a deleted token. Unreferenced
			// files can be collected after repository recovery.
			grant := []api.FeatureScope{}
			for scope := range apicore.DefaultDeviceGrant() {
				grant = append(grant, api.FeatureScope(scope))
			}
			sort.Slice(grant, func(i, j int) bool { return grant[i] < grant[j] })
			now := s.options.Clock().UTC()
			// A pairPeer pair is a sync pair on both sides, so B records A as a
			// syncPeer whatever the peer's identity advertises.
			roles := []api.DeviceRoles{}
			roleStrings := []string{}
			seen := map[string]bool{}
			for _, role := range append(peerRoles(peer.Identity.Roles), "syncPeer") {
				if seen[role] {
					continue
				}
				seen[role] = true
				roles = append(roles, api.DeviceRoles(role))
				roleStrings = append(roleStrings, role)
			}
			d := api.Device{DeviceId: peer.Identity.DeviceId, DisplayName: peer.Identity.DisplayName, CredentialExpiresAt: peer.Credential.ExpiresAt, LastSeenAt: &now, Roles: roles, Scopes: grant, ReportRelayDeviceIds: []string{}}
			p := api.PeerAuthorisationRecord{DeviceId: d.DeviceId, Roles: roleStrings, RelayAllowed: false, UpdatedAt: now}
			p.Reachability.Addresses = []string{host.Address}
			p.Reachability.LastSeenAt = &now
			p.Reachability.SpkiFingerprint = &pin
			hash := sha256.Sum256([]byte(replacement))
			cr := api.CredentialRecord{DeviceId: d.DeviceId, CreatedAt: now, ExpiresAt: d.CredentialExpiresAt, CredentialGeneration: "1", Scopes: grant, SecretRef: ref, TokenHash: hex.EncodeToString(hash[:])}
			var itemResult api.JobItemResult
			if e = itemResult.FromPeerPairingItemResult(api.PeerPairingItemResult{Kind: "peerPairingItemResult", DeviceId: d.DeviceId}); e != nil {
				return failure(e)
			}
			item := api.JobItem{ItemId: d.DeviceId, Status: "succeeded", Result: &itemResult}
			becameReachable := false
			e = s.commitItems(ctx, id, 0, []api.JobItem{item}, func(snap repository.Snapshot, rev string, q *repository.CommitRequest) error {
				previous, hadPrevious, err := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, d.DeviceId)
				if err != nil {
					return err
				}
				becameReachable = !peerReachable(previous, now)
				if hadPrevious {
					// Re-pairing refreshes the negotiated credential, but the
					// peer authorisation (relay permission and owner/origin
					// allowlists) is configured locally and must survive it.
					p.Authorisation = previous.Authorisation
					p.RelayAllowed = previous.RelayAllowed
				}
				oldDevice, hadDevice, err := read[api.Device](snap, storage.Devices, d.DeviceId)
				if err != nil {
					return err
				}
				if hadDevice && oldDevice.ReportRelayDeviceIds != nil {
					// The report-relay routing is likewise a local setting,
					// not part of what pairing negotiates.
					d.ReportRelayDeviceIds = oldDevice.ReportRelayDeviceIds
				}
				old, exists, err := read[api.CredentialRecord](snap, storage.Credentials, d.DeviceId)
				if err != nil {
					return err
				}
				if exists {
					cr.CredentialGeneration, err = next(old.CredentialGeneration)
					if err != nil {
						return err
					}
				}
				d.Revision = rev
				for _, v := range []struct {
					name  string
					value any
				}{{"Device", d}, {"PeerAuthorisationRecord", p}, {"CredentialRecord", cr}} {
					if e := s.validate(v.name, v.value); e != nil {
						return e
					}
				}
				put(q, storage.Devices, d.DeviceId, d)
				put(q, storage.PeerAuthorisations, d.DeviceId, p)
				put(q, storage.Credentials, d.DeviceId, cr)
				return nil
			})
			if e != nil {
				return e
			}
			if becameReachable && s.options.OnPeerReachable != nil {
				s.options.OnPeerReachable(d.DeviceId)
			}
			var result api.JobResult
			e = result.FromPeerPairingResult(api.PeerPairingResult{Kind: "peerPairingResult", DeviceId: d.DeviceId})
			if e != nil {
				return failure(e)
			}
			return failure(h.SetResult(ctx, result))
		})
	})
}

// Item commits use the same revision as cancellation, so neither can publish
// partial device state after the other wins. All item batches are at most 200.
func (s *Service) commitItems(ctx context.Context, id string, start int, items []api.JobItem, build func(repository.Snapshot, string, *repository.CommitRequest) error) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		q, e := s.prepareItems(snap, id, start, items, build)
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return failure(e)
		}
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}
func (s *Service) prepareItems(snap repository.Snapshot, id string, start int, items []api.JobItem, build func(repository.Snapshot, string, *repository.CommitRequest) error) (repository.CommitRequest, error) {
	q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	record, ok := snap.Job(id)
	var j api.Job
	if !ok || json.Unmarshal(record.Value, &j) != nil {
		return q, apicore.InternalError()
	}
	if j.Status != "running" {
		return q, apicore.Cancelled()
	}
	def, ok, e := read[api.JobDefinition](snap, storage.JobDefinitions, id)
	if e != nil {
		return q, e
	}
	if !ok {
		return q, apicore.InternalError()
	}
	revision, e := next(snap.Revision())
	if e != nil {
		return q, e
	}
	jr, e := next(j.Revision)
	if e != nil {
		return q, e
	}
	key := fmt.Sprintf("deviceservice:items:%s:%020d", id, start)
	if _, ok = snap.Receipt(key); ok {
		return q, apicore.PreconditionFailed()
	}
	if build != nil {
		if e = build(snap, revision, &q); e != nil {
			return q, e
		}
	}
	pageID := fmt.Sprintf("%s/%020d", id, def.ItemPages)
	page := api.JobItemPage{Items: items, Revision: jr, SnapshotCursor: pageID, EventWatermark: revision}
	if e = s.validate("JobItemPage", page); e != nil {
		return q, e
	}
	put(&q, storage.JobItems, pageID, page)
	def.ItemPages++
	put(&q, storage.JobDefinitions, id, def)
	j.Revision = jr
	j.Progress = api.JobProgress{Stage: "writing", ItemsDone: start + len(items)}
	j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + id + "/items", Cursor: id, SnapshotRevision: jr}
	if e = s.validate("Job", j); e != nil {
		return q, e
	}
	q.Jobs = []repository.JobRecord{{ID: id, Value: raw(j)}}
	q.Receipts = []repository.Receipt{{Key: key, Response: raw(map[string]int{"items": len(items)})}}
	return q, nil
}

func peerRoles(roles []api.IdentityRoles) []string {
	out := make([]string, 0, len(roles))
	for _, role := range roles {
		out = append(out, string(role))
	}
	return out
}

// contractCandidateRole reports whether a role is one of the DeviceCandidate roles the contract allows.
func contractCandidateRole(role string) bool {
	switch api.DeviceCandidateRoles(role) {
	case api.DeviceCandidateRolesHost, api.DeviceCandidateRolesReceiver, api.DeviceCandidateRolesSyncPeer:
		return true
	}
	return false
}
