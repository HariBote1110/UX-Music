package server

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/localipc"
)

type cliResidentRunner struct{}

func (cliResidentRunner) Run(ctx context.Context, _ jobs.JobHandle) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunSyncCLIResidentUsesIPCWithoutRecoveringHostJobs(t *testing.T) {
	for _, mode := range []string{"gui", "serve", "headless"} {
		t.Run(mode, func(t *testing.T) {
			runtimeData(t)
			dir, err := os.MkdirTemp("../progress/api-redesign/p4-b4", "ipc-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			dir, err = filepath.Abs(dir)
			if err != nil {
				t.Fatal(err)
			}
			release, err := instancelock.Acquire(dir, instancelock.Holder{App: "cli-test-host", Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			host := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: true})
			invitation := cliInvitation(t, host)
			session := cliValue[api.PairingSession](t, host, "startPairingSession", api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(invitation.InvitationId), Candidate: api.DeviceCandidate{DeviceId: "dev_cli_resident", DisplayName: "CLI resident", Roles: []api.DeviceCandidateRoles{"host"}}, Nonce: "cli-resident-nonce"}})
			owner := apicore.LocalPrincipal()
			owner.DeviceID = cliValue[api.Identity](t, host, "getIdentity", api.GetIdentityRequest{}).DeviceId
			job, err := host.Jobs.Accept(context.Background(), jobs.AcceptRequest{OperationID: "scanLibrary", Owner: owner})
			if err != nil {
				t.Fatal(err)
			}
			if err := host.Jobs.Start(job.JobId, cliResidentRunner{}); err != nil {
				t.Fatal(err)
			}
			before, err := host.Jobs.Get(context.Background(), apicore.LocalPrincipal(), job.JobId)
			if err != nil {
				t.Fatal(err)
			}
			listener, err := localipc.Listen(filepath.Join(dir, "ipc", "api.sock"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- host.ServeLocalIPC(ctx, listener) }()
			stopIPC := func() {
				cancel()
				if done != nil {
					if err := <-done; err != nil {
						t.Error(err)
					}
					done = nil
				}
			}
			defer stopIPC()
			output, err := captureCLI(t, []string{"--pairing-list"})
			after, getErr := host.Jobs.Get(context.Background(), apicore.LocalPrincipal(), job.JobId)
			if getErr != nil {
				t.Fatal(getErr)
			}
			if after.Status != before.Status || after.Revision != before.Revision {
				t.Errorf("resident job changed: before=%+v after=%+v", before, after)
			}
			if err != nil || !strings.Contains(output, invitation.InvitationId) || !strings.Contains(output, session.SessionId) {
				t.Fatalf("resident CLI: %v\n%s", err, output)
			}
			// This host has no NetworkProbe, so IPC must preserve its error.
			_, networkErr := cliInvoke[api.NetworkStatus](context.Background(), host, "getNetworkStatus", api.GetNetworkStatusRequest{})
			if _, err := captureCLI(t, []string{"--sync-auto-once"}); err == nil || networkErr == nil || err.Error() != networkErr.Error() {
				t.Fatalf("resident network error differs: CLI=%v host=%v", err, networkErr)
			}
			approval, err := captureCLI(t, []string{"--pairing-approve", session.SessionId})
			approved := cliValue[api.PairingSession](t, host, "getPairingSession", api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
			if err != nil || approved.State == session.State || !strings.Contains(approval, string(approved.State)) {
				t.Fatalf("resident approval: %+v %s %v", approved, approval, err)
			}
			invitation = cliInvitation(t, host)
			session = cliValue[api.PairingSession](t, host, "startPairingSession", api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(invitation.InvitationId), Candidate: api.DeviceCandidate{DeviceId: "dev_cli_reject", DisplayName: "CLI reject", Roles: []api.DeviceCandidateRoles{"host"}}, Nonce: "cli-reject-nonce"}})
			rejection, err := captureCLI(t, []string{"--pairing-reject", session.SessionId})
			rejected := cliValue[api.PairingSession](t, host, "getPairingSession", api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
			unchanged := cliValue[api.PairingInvitation](t, host, "getPairingInvitation", api.GetPairingInvitationRequest{Path: api.GetPairingInvitationPath{Id: invitation.InvitationId}})
			if err != nil || rejected.State == session.State || !strings.Contains(rejection, string(rejected.State)) || unchanged.State != invitation.State || unchanged.Revision != invitation.Revision {
				t.Fatalf("resident session rejection: %+v invitation=%+v output=%s err=%v", rejected, unchanged, rejection, err)
			}
			after, err = host.Jobs.Get(context.Background(), apicore.LocalPrincipal(), job.JobId)
			if err != nil || after.Status != before.Status || after.Revision != before.Revision {
				t.Fatalf("pairing CLI changed resident job: %+v %v", after, err)
			}
			stopIPC()
			if _, err := captureCLI(t, []string{"--pairing-create"}); err == nil || !strings.Contains(err.Error(), "resident host IPC unavailable") {
				t.Fatalf("missing IPC must fail without an in-process fallback: %v", err)
			}
			after, err = host.Jobs.Get(context.Background(), apicore.LocalPrincipal(), job.JobId)
			if err != nil {
				t.Fatal(err)
			}
			if after.Status != before.Status || after.Revision != before.Revision {
				t.Fatalf("unavailable IPC recovered resident job: %+v", after)
			}
		})
	}
}

func captureCLI(t *testing.T, args []string) (string, error) {
	t.Helper()
	output, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	previous := os.Stdout
	os.Stdout = output
	defer func() { os.Stdout = previous }()
	handled, callErr := RunSyncCLI(args)
	if !handled {
		t.Fatal("CLI command was not handled")
	}
	if _, err := output.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(output)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), callErr
}

func TestRunSyncCLIStandaloneHoldsInstanceLock(t *testing.T) {
	dir := runtimeData(t)
	input, inputWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer inputWriter.Close()
	outputReader, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outputReader.Close()
	defer output.Close()
	previousIn, previousOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = input, output
	defer func() { os.Stdin, os.Stdout = previousIn, previousOut }()
	prompted := make(chan struct{})
	go func() {
		var buf [1]byte
		_, _ = outputReader.Read(buf[:])
		close(prompted)
		_, _ = io.Copy(io.Discard, outputReader)
	}()
	done := make(chan error, 1)
	go func() { _, err := RunSyncCLI([]string{"--sync-pair", "https://127.0.0.1:443"}); done <- err }()
	select {
	case <-prompted:
		release, err := instancelock.Acquire(dir, instancelock.Holder{App: "competing-host", Mode: "serve"})
		if release != nil {
			release()
		}
		var conflict *instancelock.ConflictError
		if !errors.As(err, &conflict) {
			t.Errorf("CLI runtime did not hold the instance lock: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Error("CLI did not reach the pairing prompt")
	}
	inputWriter.Close()
	if err := <-done; err == nil {
		t.Error("missing pairing input was accepted")
	}
	release, err := instancelock.Acquire(dir, instancelock.Holder{App: "next-host", Mode: "serve"})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := captureCLI(t, []string{"--pairing-create"}); err != nil {
		t.Fatal(err)
	}
	host := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: true})
	invitations := cliValue[api.PairingInvitationPage](t, host, "listPairingInvitations", api.ListPairingInvitationsRequest{})
	if len(invitations.Items) == 0 {
		t.Fatal("standalone CLI did not persist the invitation")
	}
}
