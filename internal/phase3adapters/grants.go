package phase3adapters

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Groups contain platform-issued IDs only; ownership and expiry remain in the platform store.
const grantGroupPrefix = "grant_group_"

type grantResolver struct{ *platformservice.Service }

func (g grantResolver) ResolveGrant(ctx context.Context, c application.Caller, id api.GrantId) ([]string, api.FileGrantKind, error) {
	if !strings.HasPrefix(id, grantGroupPrefix) {
		return g.Service.ResolveGrant(ctx, c, id)
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, grantGroupPrefix))
	var ids []string
	if err != nil || len(b) > 1<<20 || json.Unmarshal(b, &ids) != nil || len(ids) == 0 {
		return nil, "", apicore.InvalidRequest()
	}
	paths := []string{}
	for _, part := range ids {
		if strings.HasPrefix(part, grantGroupPrefix) {
			return nil, "", apicore.InvalidRequest()
		}
		p, kind, err := g.Service.ResolveGrant(ctx, c, part)
		if err != nil {
			return nil, "", err
		}
		if kind != "file" {
			return nil, "", apicore.InvalidRequest()
		}
		paths = append(paths, p...)
	}
	return paths, "file", nil
}

type grantIssuer struct{ platform *platformservice.Service }

func (g grantIssuer) IssueFileGrant(ctx context.Context, c application.Caller, paths []string) (api.GrantId, error) {
	if c.Principal.Kind != apicore.Local || c.Principal.DeviceID != "" {
		return "", apicore.PermissionDenied()
	}
	if len(paths) == 0 {
		return "", apicore.InvalidRequest()
	}
	ids := make([]string, 0, len(paths))
	for _, path := range paths {
		grant, err := g.platform.IssueGrant(ctx, "file", path)
		if err != nil {
			return "", err
		}
		ids = append(ids, grant.GrantId)
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	return grantGroupPrefix + base64.RawURLEncoding.EncodeToString(encoded(ids)), nil
}
func libraryRoots(ctx context.Context, repo repository.Repository) ([]string, error) {
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		return nil, apicore.InternalError()
	}
	defer snap.Close()
	paths := []string{}
	for after := ""; ; {
		rows, next := snap.List(storage.LibraryRootLocators, repository.ListOptions{After: after, Limit: 200})
		for _, row := range rows {
			var locator api.FileLocator
			if json.Unmarshal(row.Value, &locator) != nil {
				return nil, apicore.InternalError()
			}
			paths = append(paths, locator.Path)
		}
		if snap.Err() != nil {
			return nil, apicore.InternalError()
		}
		if next == "" {
			return paths, nil
		}
		after = next
	}
}
