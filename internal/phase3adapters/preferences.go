package phase3adapters

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/migration"
	"ux-music-sidecar/internal/repository"
)

func encoded(v any) []byte { b, _ := json.Marshal(v); return b }
func digest(v any) string  { h := sha256.Sum256(encoded(v)); return hex.EncodeToString(h[:]) }

type importReceipt struct {
	Hash   string
	Result api.MutationReceipt
}

var importSchema struct {
	sync.Once
	schema *openapi3.SchemaRef
	err    error
}

func validateImport(q api.ImportLegacyDevicePreferencesRequest) error {
	importSchema.Do(func() {
		var doc *openapi3.T
		doc, importSchema.err = openapi3.NewLoader().LoadFromData(registry.Spec)
		if importSchema.err == nil {
			importSchema.schema = doc.Components.Schemas["ImportLegacyDevicePreferencesRequest"]
		}
	})
	if importSchema.err != nil || importSchema.schema == nil {
		return apicore.InternalError()
	}
	var v any
	_ = json.Unmarshal(encoded(q), &v)
	if importSchema.schema.Value.VisitJSON(v) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}

// Staging reuses migration validation and one-time semantics without a nested durable commit.
type stagedImport struct {
	repository.Repository
	snapshot repository.Snapshot
	commit   repository.CommitRequest
}
type borrowedSnapshot struct{ repository.Snapshot }

func (borrowedSnapshot) Close() error { return nil }
func (s *stagedImport) Snapshot(context.Context) (repository.Snapshot, error) {
	return borrowedSnapshot{s.snapshot}, nil
}
func (s *stagedImport) Commit(_ context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	n, err := strconv.ParseUint(q.ExpectedRevision, 10, 64)
	if err != nil || n == ^uint64(0) {
		return repository.CommitResult{}, apicore.InternalError()
	}
	s.commit = q
	return repository.CommitResult{Revision: strconv.FormatUint(n+1, 10)}, nil
}
func (p *devicePort) ImportLegacyDevicePreferences(ctx context.Context, c application.Caller, q api.ImportLegacyDevicePreferencesRequest) (api.MutationReceipt, error) {
	var zero api.MutationReceipt
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if c.Principal.Kind != apicore.Local && c.Principal.Kind != apicore.Device {
		return zero, apicore.Unauthenticated()
	}
	if !c.Principal.Scopes.Has("playback.control") {
		return zero, apicore.PermissionDenied()
	}
	if c.Principal.Kind == apicore.Device && c.Principal.DeviceID != q.Body.TargetDeviceId {
		return zero, apicore.PermissionDenied()
	}
	if err := validateImport(q); err != nil {
		return zero, err
	}
	key := "phase3:devicePreferences:" + digest([]any{c.Principal.Kind, c.Principal.DeviceID, c.Principal.CredentialGeneration, c.RequestID})
	hash := digest(q)
	for attempt := 0; attempt < 8; attempt++ {
		snap, err := p.c.options.Repository.Snapshot(ctx)
		if err != nil {
			return zero, apicore.InternalError()
		}
		receipt, exists := snap.Receipt(key)
		if snap.Err() != nil {
			snap.Close()
			return zero, apicore.InternalError()
		}
		if exists {
			var saved importReceipt
			err = json.Unmarshal(receipt.Response, &saved)
			snap.Close()
			if err != nil {
				return zero, apicore.InternalError()
			}
			if saved.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			return saved.Result, nil
		}
		stage := &stagedImport{Repository: p.c.options.Repository, snapshot: snap}
		_, err = migration.ImportDevicePreferences(ctx, stage, q.Body)
		if err != nil {
			snap.Close()
			return zero, apicore.InternalError()
		}
		if stage.commit.ExpectedRevision == "" {
			stage.commit.ExpectedRevision = snap.Revision()
		}
		n, err := strconv.ParseUint(snap.Revision(), 10, 64)
		snapErr := snap.Err()
		snap.Close()
		if err != nil || n == ^uint64(0) || snapErr != nil {
			return zero, apicore.InternalError()
		}
		revision := strconv.FormatUint(n+1, 10)
		result := api.MutationReceipt{RequestId: c.RequestID, AcceptedRevision: revision, CommitId: "preferences_" + revision}
		stage.commit.Receipts = append(stage.commit.Receipts, repository.Receipt{Key: key, Response: encoded(importReceipt{Hash: hash, Result: result})})
		_, err = p.c.options.Repository.Commit(ctx, stage.commit)
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		if err != nil {
			return zero, apicore.InternalError()
		}
		return result, nil
	}
	return zero, apicore.ResourceBusy()
}
