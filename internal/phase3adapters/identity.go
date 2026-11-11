package phase3adapters

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/google/uuid"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func ensureHost(ctx context.Context, repo repository.Repository) (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		s, err := repo.Snapshot(ctx)
		if err != nil {
			return "", apicore.InternalError()
		}
		b, exists := s.Get(storage.LocalIdentity, storage.SingletonID)
		revision := s.Revision()
		err = s.Err()
		s.Close()
		if err != nil {
			return "", apicore.InternalError()
		}
		var identity api.LocalIdentity
		if exists {
			if json.Unmarshal(b, &identity) != nil || identity.DeviceId == "" {
				return "", apicore.InternalError()
			}
			return identity.DeviceId, nil
		}
		identity.DeviceId = "dev_" + uuid.NewString()
		b, _ = json.Marshal(identity)
		_, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: b}}, ChangeLog: []repository.ChangeLogEntry{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: b}}})
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		if err != nil {
			return "", apicore.InternalError()
		}
		return identity.DeviceId, nil
	}
	return "", apicore.ResourceBusy()
}
func (p *devicePort) GetIdentity(ctx context.Context, _ application.Caller, _ api.GetIdentityRequest) (api.Identity, error) {
	if err := ctx.Err(); err != nil {
		return api.Identity{}, err
	}
	name, err := os.Hostname()
	if err != nil {
		return api.Identity{}, apicore.InternalError()
	}
	return api.Identity{DeviceId: p.c.host, DisplayName: name, ApiMajor: 1, ContractVersion: "1.0.0", Roles: LocalIdentityRoles()}, nil
}

// LocalIdentityRoles is the single definition of the roles this device declares.
// The contract getIdentity response and the mDNS advertisement both read it.
func LocalIdentityRoles() []api.IdentityRoles {
	return []api.IdentityRoles{api.IdentityRolesHost}
}
