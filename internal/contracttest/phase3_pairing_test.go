package contracttest

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/server"
)

func TestPhase3PairingAndDevices(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "createPairingInvitation") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			verifier := &phase3CredentialVerifier{}
			f := newFixture(t, server.APIRuntimeOptions{Verifier: verifier})
			verifier.delegate = f.runtime.CredentialVerifier()
			local := newEndpoint(t, f, tr)
			receiver := newEndpoint(t, f, lan)
			// Exercise the production verifier instead of the harness's token fake.
			invitation := invoke[api.PairingInvitation](t, local, "createPairingInvitation", map[string]any{"body": api.PairingInvitationCreate{Mode: "qr"}})
			candidate := api.DeviceCandidate{DeviceId: "dev_contract", DisplayName: "Receiver", Roles: []api.DeviceCandidateRoles{"receiver", "syncPeer"}}
			secret := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
			credential := invoke[api.DeviceCredential](t, receiver, "redeemPairingInvitation", map[string]any{"body": api.PairingRedeem{InvitationId: invitation.InvitationId, Candidate: candidate, Nonce: "nonce", Secret: *invitation.Secret, ReplacementToken: secret}})
			devices := invoke[api.DevicePage](t, local, "listDevices", map[string]any{})
			if len(devices.Items) != 1 {
				t.Fatal("paired device missing")
			}
			updated := invoke[api.Device](t, local, "updateDevice", pathInput(credential.DeviceId, map[string]any{"expectedRevision": devices.Items[0].Revision, "displayName": map[string]any{"kind": "set", "value": "Renamed"}}))
			if updated.DisplayName != "Renamed" {
				t.Fatal("device rename failed")
			}
			receiver.token = secret
			u := invoke[api.Upload](t, local, "createUpload", map[string]any{"body": api.UploadCreate{Purpose: "lyrics", ByteSize: "1", Sha256: hashByte('x'), ContentType: "text/plain"}})
			local.uploadChunk(t, u.UploadId, 0, []byte{'x'})
			asset := invoke[api.Asset](t, local, "commitUpload", pathInput(u.UploadId, api.UploadCommit{ExpectedByteSize: "1", Sha256: hashByte('x')}))
			var resource api.MediaResource
			resource.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: asset.AssetId})
			resolve := func() {
				invoke[api.MediaResolution](t, receiver, "resolveMedia", map[string]any{"body": api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "download"}})
				if !f.runtime.Media.ActiveLease(asset.AssetId) {
					t.Fatal("receiver media lease missing")
				}
			}
			resolve()
			nextToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
			next := invoke[api.DeviceCredential](t, receiver, "rotateCredential", map[string]any{"body": api.CredentialRotate{ExpectedGeneration: credential.CredentialGeneration, ReplacementToken: nextToken}})
			if next.CredentialGeneration == credential.CredentialGeneration {
				t.Fatal("rotation did not advance generation")
			}
			if f.runtime.Media.ActiveLease(asset.AssetId) {
				t.Fatal("old generation media lease survived rotation")
			}
			receiver.token = nextToken
			resolve()
			invoke[api.MutationReceipt](t, local, "revokeDevice", pathInput(credential.DeviceId, api.DeviceIdRequest{Id: credential.DeviceId}))
			if f.runtime.Media.ActiveLease(asset.AssetId) {
				t.Fatal("revoked media lease survived")
			}
		})
	}
}

type phase3CredentialVerifier struct{ delegate apihttp.CredentialVerifier }

func (v *phase3CredentialVerifier) Verify(ctx context.Context, token string) (apicore.Principal, error) {
	return v.delegate.Verify(ctx, token)
}
