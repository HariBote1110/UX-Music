package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/localipc"
)

type cliSingleItemPages struct {
	cliTransport
	pages map[string]int
}

func (p *cliSingleItemPages) invokeCLI(ctx context.Context, operation, requestID string, input json.RawMessage) (json.RawMessage, error) {
	if operation == "listPairingInvitations" || operation == "listPairingSessions" {
		var request struct {
			Query map[string]any `json:"query"`
		}
		if err := json.Unmarshal(input, &request); err != nil {
			return nil, err
		}
		if request.Query == nil {
			request.Query = map[string]any{}
		}
		request.Query["limit"] = 1
		var err error
		input, err = json.Marshal(request)
		if err != nil {
			return nil, err
		}
		p.pages[operation]++
	}
	return p.cliTransport.invokeCLI(ctx, operation, requestID, input)
}

func TestServiceCLIIPCJobAndPagination(t *testing.T) {
	a, b := cliRuntime(t), cliRuntime(t)
	remote := cliTLS(t, b)
	dir, err := os.MkdirTemp("../progress/api-redesign/p4-b4", "ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path, err := filepath.Abs(filepath.Join(dir, "ipc", "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := localipc.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.ServeLocalIPC(ctx, listener) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client := newCLIIPCClient(path)
	defer client.transport.CloseIdleConnections()
	invitation := cliQRInvitation(t, b)
	out, err := cliRun(t, client, invitation.SpkiFingerprint+"\n"+invitation.InvitationId+"\n"+*invitation.Secret+"\n", "--sync-pair", remote.URL)
	if err != nil {
		t.Fatalf("IPC pairing job: %v\n%s", err, out)
	}
	peerID := cliValue[api.Identity](t, b, "getIdentity", api.GetIdentityRequest{}).DeviceId
	if !strings.Contains(out, peerID) {
		t.Fatalf("IPC pairing result missing peer %s: %s", peerID, out)
	}
	out, err = cliRun(t, client, "", "--sync-auto-once")
	if err != nil || !strings.Contains(out, peerID) {
		t.Fatalf("IPC sync job and items: %v\n%s", err, out)
	}
	first := cliInvitation(t, a)
	second := cliInvitation(t, a)
	limit := 1
	query := &api.ListPairingInvitationsQuery{Limit: &limit}
	page, err := cliInvoke[api.PairingInvitationPage](ctx, client, "listPairingInvitations", api.ListPairingInvitationsRequest{Query: query})
	if err != nil || len(page.Items) != limit || page.NextCursor == nil {
		t.Fatalf("IPC first page: %+v %v", page, err)
	}
	query.Cursor, query.SnapshotRevision = page.NextCursor, &page.Revision
	next, err := cliInvoke[api.PairingInvitationPage](ctx, client, "listPairingInvitations", api.ListPairingInvitationsRequest{Query: query})
	if err != nil || len(next.Items) != limit || next.Items[0].InvitationId == page.Items[0].InvitationId {
		t.Fatalf("IPC second page: %+v %v", next, err)
	}
	ids := map[string]bool{page.Items[0].InvitationId: true, next.Items[0].InvitationId: true}
	if !ids[first.InvitationId] || !ids[second.InvitationId] {
		t.Fatalf("IPC pagination omitted invitations: %+v", ids)
	}
	pending := []api.PairingSession{}
	for i, inv := range []api.PairingInvitation{first, second} {
		pending = append(pending, cliValue[api.PairingSession](t, a, "startPairingSession", api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(inv.InvitationId), Candidate: api.DeviceCandidate{DeviceId: fmt.Sprintf("dev_cli_page_%d", i), DisplayName: fmt.Sprintf("CLI page %d", i), Roles: []api.DeviceCandidateRoles{"host"}}, Nonce: inv.InvitationId}}))
	}
	pages := &cliSingleItemPages{cliTransport: client, pages: map[string]int{}}
	out, err = cliRun(t, pages, "", "--pairing-list")
	if err != nil || pages.pages["listPairingInvitations"] != len(ids) || pages.pages["listPairingSessions"] != len(pending) {
		t.Fatalf("CLI IPC pagination: pages=%+v err=%v output=%s", pages.pages, err, out)
	}
	for _, session := range pending {
		if strings.Count(out, session.SessionId) != 1 {
			t.Fatalf("pending session missing or duplicated: %s output=%s", session.SessionId, out)
		}
	}
	for _, inv := range []api.PairingInvitation{first, second} {
		if strings.Contains(out, *inv.Code) {
			t.Fatal("pairing list leaked an invitation code")
		}
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err := cliInvoke[api.Identity](cancelled, client, "getIdentity", api.GetIdentityRequest{}); err == nil {
		t.Fatal("cancelled IPC call succeeded")
	}
}
