package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

// One-shot commands have no LAN listener. DeviceService adds the persisted
// peer reachability and the runtime TLS identity to this local probe.
type cliNetworkProbe struct{}

func (cliNetworkProbe) Status(ctx context.Context) (api.NetworkStatus, error) {
	return api.NetworkStatus{Addresses: []string{}, Port: 0, TlsRequired: true}, ctx.Err()
}

// cliTransport keeps command behaviour independent of runtime ownership.
type cliTransport interface {
	invokeCLI(context.Context, string, string, json.RawMessage) (json.RawMessage, error)
}

func (r *APIRuntime) invokeCLI(ctx context.Context, operation, requestID string, input json.RawMessage) (json.RawMessage, error) {
	result, failure := r.Dispatcher.Invoke(ctx, apicore.Request{OperationID: operation, RequestID: requestID, Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: input})
	if failure != nil {
		return nil, failure
	}
	envelope, ok := result.Body.(apicore.ResponseEnvelope)
	if !ok {
		return nil, fmt.Errorf("%s: missing response envelope", operation)
	}
	return json.Marshal(envelope.Result)
}

func cliInvoke[T any](ctx context.Context, r cliTransport, operation string, input any) (T, error) {
	var value T
	raw, err := json.Marshal(input)
	if err != nil {
		return value, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return value, err
	}
	result, err := r.invokeCLI(ctx, operation, "cli_"+hex.EncodeToString(nonce[:]), raw)
	if err != nil {
		return value, err
	}
	err = json.Unmarshal(result, &value)
	return value, err
}

func runServiceCLI(ctx context.Context, r cliTransport, args []string, input io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("no service command given")
	}
	switch args[0] {
	case "--sync-pair":
		if len(args) != 2 {
			return fmt.Errorf("--sync-pair requires a peer HTTPS URL")
		}
		address, err := cliPeerAddress(args[1])
		if err != nil {
			return err
		}
		reader := bufio.NewReader(input)
		values := make([]string, 3)
		for i, label := range []string{"Peer SPKI fingerprint", "Invitation ID", "Invitation code or secret"} {
			if _, err := fmt.Fprintf(out, "%s: ", label); err != nil {
				return err
			}
			line, err := reader.ReadString('\n')
			if err != nil && err != io.EOF {
				return err
			}
			values[i] = strings.TrimSpace(line)
			if values[i] == "" {
				return fmt.Errorf("%s is required; obtain it from the peer's displayed invitation", label)
			}
		}
		// DNS targets must first be present in the service's bounded discovery cache.
		host, _, _ := net.SplitHostPort(address)
		if net.ParseIP(host) == nil {
			timeout := 3000
			job, err := cliInvoke[api.Job](ctx, r, "discoverDevices", api.DiscoverDevicesRequest{Body: api.DiscoveryRequest{TimeoutMilliseconds: &timeout}})
			if err != nil {
				return err
			}
			if err := waitCLIJob(ctx, r, job, out); err != nil {
				return err
			}
		}
		job, err := cliInvoke[api.Job](ctx, r, "pairPeer", api.PairPeerRequest{Body: api.PeerPairingRequest{Address: address, SpkiFingerprint: values[0], InvitationId: values[1], Secret: values[2]}})
		if err != nil {
			return err
		}
		return waitCLIJob(ctx, r, job, out)
	case "--sync-auto-once", "--sync-pull", "--sync-pull-one":
		return cliRunSync(ctx, r, args, out)
	case "--pairing-create":
		if len(args) != 1 {
			return fmt.Errorf("--pairing-create takes no arguments")
		}
		inv, err := cliInvoke[api.PairingInvitation](ctx, r, "createPairingInvitation", api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "code"}})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "Invitation %s expires %s\nSPKI fingerprint: %s\nCode: %s\nApprove the pending session with --pairing-approve <session-id> before the candidate confirms this code.\n", inv.InvitationId, inv.ExpiresAt.Format(time.RFC3339), inv.SpkiFingerprint, *inv.Code)
		return err
	case "--pairing-list":
		query := &api.ListPairingInvitationsQuery{}
		for {
			page, err := cliInvoke[api.PairingInvitationPage](ctx, r, "listPairingInvitations", api.ListPairingInvitationsRequest{Query: query})
			if err != nil {
				return err
			}
			for _, inv := range page.Items {
				fmt.Fprintf(out, "Invitation %s: %s, expires %s\n", inv.InvitationId, inv.State, inv.ExpiresAt.Format(time.RFC3339))
			}
			if page.NextCursor == nil {
				break
			}
			query.Cursor, query.SnapshotRevision = page.NextCursor, &page.Revision
		}
		sessions := &api.ListPairingSessionsQuery{}
		for {
			page, err := cliInvoke[api.PairingSessionPage](ctx, r, "listPairingSessions", api.ListPairingSessionsRequest{Query: sessions})
			if err != nil {
				return err
			}
			for _, session := range page.Items {
				if err := printCLIPairingSession(out, session); err != nil {
					return err
				}
			}
			if page.NextCursor == nil {
				break
			}
			sessions.Cursor, sessions.SnapshotRevision = page.NextCursor, &page.Revision
		}
		for _, id := range args[1:] {
			session, err := cliInvoke[api.PairingSession](ctx, r, "getPairingSession", api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: id}})
			if err != nil {
				return err
			}
			if err := printCLIPairingSession(out, session); err != nil {
				return err
			}
		}
		return nil
	case "--pairing-approve", "--pairing-reject":
		if len(args) != 2 {
			return fmt.Errorf("%s requires a session ID", args[0])
		}
		var session api.PairingSession
		var err error
		if args[0] == "--pairing-approve" {
			session, err = cliInvoke[api.PairingSession](ctx, r, "approvePairingSession", api.ApprovePairingSessionRequest{Path: api.ApprovePairingSessionPath{Id: args[1]}})
		} else {
			session, err = cliInvoke[api.PairingSession](ctx, r, "rejectPairingSession", api.RejectPairingSessionRequest{Path: api.RejectPairingSessionPath{Id: args[1]}})
		}
		if err != nil {
			return err
		}
		return printCLIPairingSession(out, session)
	}
	return fmt.Errorf("unknown service CLI command")
}

func printCLIPairingSession(out io.Writer, session api.PairingSession) error {
	details := ""
	if session.InvitationId != nil {
		details += fmt.Sprintf(", invitation %s", *session.InvitationId)
	}
	if session.Candidate != nil {
		details += fmt.Sprintf(", candidate %s (%s)", session.Candidate.DisplayName, session.Candidate.DeviceId)
	}
	_, err := fmt.Fprintf(out, "Session %s: %s, expires %s%s\n", session.SessionId, session.State, session.ExpiresAt.Format(time.RFC3339), details)
	return err
}

func cliPeerAddress(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("peer URL must be an HTTPS origin")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port), nil
}

func cliRunSync(ctx context.Context, r cliTransport, args []string, out io.Writer) error {
	direction := api.SyncRunCreateDirection("both")
	address := ""
	if args[0] != "--sync-auto-once" {
		if len(args) != 2 {
			return fmt.Errorf("%s requires a paired peer HTTPS URL", args[0])
		}
		var err error
		address, err = cliPeerAddress(args[1])
		if err != nil {
			return err
		}
		direction = "pull"
		if args[0] == "--sync-pull-one" {
			fmt.Fprintln(out, "Deprecated: --sync-pull-one runs a full pull; runSync has no track limit.")
		}
	} else if len(args) != 1 {
		return fmt.Errorf("--sync-auto-once takes no arguments")
	}
	network, err := cliInvoke[api.NetworkStatus](ctx, r, "getNetworkStatus", api.GetNetworkStatusRequest{})
	if err != nil {
		return err
	}
	peers := map[string]bool{}
	if network.Peers != nil {
		for _, peer := range *network.Peers {
			if address == "" {
				peers[peer.DeviceId] = true
				continue
			}
			for _, candidate := range peer.Addresses {
				if !strings.HasPrefix(candidate, "https://") {
					candidate = "https://" + candidate
				}
				if normal, err := cliPeerAddress(candidate); err == nil && normal == address {
					peers[peer.DeviceId] = true
				}
			}
		}
	}
	ids := []string{}
	query := &api.ListDevicesQuery{}
	for {
		page, err := cliInvoke[api.DevicePage](ctx, r, "listDevices", api.ListDevicesRequest{Query: query})
		if err != nil {
			return err
		}
		for _, device := range page.Items {
			read, write := false, false
			for _, scope := range device.Scopes {
				read = read || scope == "sync.read"
				write = write || scope == "sync.write"
			}
			if peers[device.DeviceId] && device.RevokedAt == nil && device.CredentialExpiresAt.After(time.Now()) && read && write {
				ids = append(ids, device.DeviceId)
			}
		}
		if page.NextCursor == nil {
			break
		}
		query.Cursor, query.SnapshotRevision = page.NextCursor, &page.Revision
	}
	if len(ids) == 0 {
		if address != "" {
			return fmt.Errorf("no authorised sync peer matches that URL; pair it first")
		}
		_, err := fmt.Fprintln(out, "No authorised sync peers.")
		return err
	}
	policy, err := cliInvoke[api.SyncPolicy](ctx, r, "getSyncPolicy", api.GetSyncPolicyRequest{})
	if err != nil {
		return err
	}
	if args[0] == "--sync-auto-once" {
		direction = api.SyncRunCreateDirection(policy.Direction)
	}
	job, err := cliInvoke[api.Job](ctx, r, "runSync", api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: ids, Direction: direction, CatalogueOnly: policy.CatalogueOnly, Encoding: policy.Encoding}})
	if err != nil {
		return err
	}
	return waitCLIJob(ctx, r, job, out)
}

func waitCLIJob(ctx context.Context, r cliTransport, job api.Job, out io.Writer) error {
	for job.Status == "queued" || job.Status == "running" || job.Status == "waitingForOwner" || job.Status == "cancelling" {
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		var err error
		job, err = cliInvoke[api.Job](ctx, r, "getJob", api.GetJobRequest{Path: api.GetJobPath{Id: job.JobId}})
		if err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "%s job %s: %s, completed items: %d\n", job.OperationId, job.JobId, job.Status, job.Progress.ItemsDone)
	if job.Result != nil && job.OperationId == "pairPeer" {
		paired, err := job.Result.AsPeerPairingResult()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Authorised peer: %s\n", paired.DeviceId)
	}
	if job.Result != nil && job.OperationId == "runSync" {
		result, err := job.Result.AsSyncRunResult()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Resumable: %t\n", result.Resumable)
		if result.PauseReason != nil {
			fmt.Fprintf(out, "Pause reason: %s\n", *result.PauseReason)
		}
		query := &api.ListJobItemsQuery{}
		for {
			page, err := cliInvoke[api.JobItemPage](ctx, r, "listJobItems", api.ListJobItemsRequest{Path: api.ListJobItemsPath{Id: job.JobId}, Query: query})
			if err != nil {
				return err
			}
			for _, item := range page.Items {
				if item.Result == nil {
					continue
				}
				transfer, err := item.Result.AsSyncTransferItemResult()
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "Peer %s %s: %s, imported %d, deferred %d, rejected %d\n", transfer.PeerDeviceId, transfer.Direction, item.Status, transfer.Imported, transfer.Deferred, transfer.Rejected)
			}
			if page.NextCursor == nil {
				break
			}
			query.Cursor, query.SnapshotRevision = page.NextCursor, &page.Revision
		}
	}
	if job.Status != "succeeded" {
		if job.Error != nil {
			return fmt.Errorf("%s: %s", job.Error.Code, job.Error.Message)
		}
		return fmt.Errorf("%s job %s ended with %s", job.OperationId, job.JobId, job.Status)
	}
	return nil
}
