// Package lyricsservice implements the transport-independent lyrics operations.
package lyricsservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type JobAcceptor interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}

// FileReader resolves an authorised upload or local grant, never a caller path.
// kind is "upload" or "grant". Implementations enforce ownership and purpose.
type FileReader interface {
	Read(context.Context, application.Caller, string, string) (ImportFile, error)
}
type ImportFile struct {
	Name string
	Text []byte
}

// TrackLookup reads from the supplied request snapshot only.
type TrackLookup interface {
	Lookup(repository.Snapshot, api.TrackId) (api.Track, error)
}

// TextAssets stages immutable bytes and issues a real, principal-bound media
// lease. Staging may leave an unreferenced asset if the repository commit fails.
// Implementations must be safe to retry for the same content-addressed asset.
type TextAssets interface {
	Prepare(context.Context, application.Caller, api.Asset, []byte) (api.MediaLease, error)
}

type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Jobs       JobAcceptor
	Files      FileReader
	Tracks     TrackLookup
	Assets     TextAssets
}
type Service struct {
	options     Options
	schemas     map[string]*openapi3.SchemaRef
	contractErr error
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Tracks == nil {
		o.Tracks = storedTracks{}
	}
	doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s := &Service{options: o, contractErr: e}
	if e == nil {
		s.schemas = doc.Components.Schemas
	}
	return s
}

type storedTracks struct{}

func (storedTracks) Lookup(s repository.Snapshot, id api.TrackId) (api.Track, error) {
	var t api.Track
	b, ok := s.Get(storage.Tracks, id)
	if s.Err() != nil {
		return t, apicore.InternalError()
	}
	if !ok {
		return t, apicore.NotFound()
	}
	if json.Unmarshal(b, &t) != nil {
		return t, apicore.InternalError()
	}
	return t, nil
}
func (s *Service) validate(name string, v any) error {
	if s.contractErr != nil {
		return apicore.InternalError()
	}
	b, e := json.Marshal(v)
	if e != nil {
		return apicore.InvalidRequest()
	}
	var x any
	if json.Unmarshal(b, &x) != nil {
		return apicore.InvalidRequest()
	}
	schema := s.schemas[name]
	if schema == nil {
		return apicore.InternalError()
	}
	if schema.Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func publicError(e error) error {
	if e == nil {
		return nil
	}
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	if errors.Is(e, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	return apicore.InternalError()
}
func readDocument(snap repository.Snapshot, id string) (api.LyricsDocument, error) {
	d := api.LyricsDocument{TrackId: id, Revision: "0", Cues: []api.LyricsCue{}}
	raw, ok := snap.Get(storage.Lyrics, id)
	if snap.Err() != nil {
		return d, apicore.InternalError()
	}
	if ok && json.Unmarshal(raw, &d) != nil {
		return d, apicore.InternalError()
	}
	return d, nil
}
func (s *Service) GetLyrics(ctx context.Context, c application.Caller, q api.GetLyricsRequest) (api.LyricsDocument, error) {
	var d api.LyricsDocument
	if e := s.validate("GetLyricsRequest", q); e != nil {
		return d, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return d, publicError(e)
	}
	defer snap.Close()
	if _, e = s.options.Tracks.Lookup(snap, q.Path.Id); e != nil {
		return d, publicError(e)
	}
	return readDocument(snap, q.Path.Id)
}
func nextRevision(rev string) (string, error) {
	n, e := strconv.ParseUint(rev, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func patchString(previous *string, p *api.StringPatch) (*string, error) {
	if p == nil {
		return previous, nil
	}
	kind, e := p.Discriminator()
	if e != nil {
		return nil, apicore.InvalidRequest()
	}
	switch kind {
	case "clear":
		return nil, nil
	case "set":
		v, e := p.AsSetString()
		if e != nil {
			return nil, apicore.InvalidRequest()
		}
		return &v.Value, nil
	default:
		return nil, apicore.InvalidRequest()
	}
}
func (s *Service) PutLyrics(ctx context.Context, c application.Caller, q api.PutLyricsRequest) (api.LyricsDocument, error) {
	var d api.LyricsDocument
	if e := s.validate("PutLyricsRequest", q); e != nil {
		return d, e
	}
	raw, e := s.mutate(ctx, c, "putLyrics", q, func(snap repository.Snapshot) (any, []repository.EntityChange, error) {
		if _, e := s.options.Tracks.Lookup(snap, q.Path.Id); e != nil {
			return nil, nil, e
		}
		previous, e := readDocument(snap, q.Path.Id)
		if e != nil {
			return nil, nil, e
		}
		if previous.Revision != q.Body.ExpectedRevision {
			e := apicore.RevisionConflict()
			e.CurrentRevision = previous.Revision
			return nil, nil, e
		}
		text, e := patchString(previous.Text, q.Body.Text)
		if e != nil {
			return nil, nil, e
		}
		translation, e := patchString(previous.Translation, q.Body.Translation)
		if e != nil {
			return nil, nil, e
		}
		// An absent translationFormat keeps the stored one. A translation set without a format is plain.
		translationFormat := previous.TranslationFormat
		switch {
		case translation == nil:
			translationFormat = nil
		case q.Body.TranslationFormat != nil:
			format := api.LyricsDocumentTranslationFormat(*q.Body.TranslationFormat)
			translationFormat = &format
		case q.Body.Translation != nil:
			plain := api.LyricsDocumentTranslationFormat("plain")
			translationFormat = &plain
		}
		content := ""
		if text != nil {
			content = *text
		}
		cues, e := parse(string(q.Body.Format), content)
		if e != nil {
			return nil, nil, e
		}
		revision, e := nextRevision(snap.Revision())
		if e != nil {
			return nil, nil, e
		}
		format := api.LyricsDocumentFormat(q.Body.Format)
		d := api.LyricsDocument{TrackId: q.Path.Id, Revision: revision, Available: content != "", Format: &format, Text: text, Translation: translation, TranslationFormat: translationFormat, Cues: cues}
		value, e := json.Marshal(d)
		if e != nil {
			return nil, nil, e
		}
		return d, []repository.EntityChange{{Collection: storage.Lyrics, ID: d.TrackId, Value: value}}, nil
	})
	if e != nil {
		return d, e
	}
	if json.Unmarshal(raw, &d) != nil {
		return d, apicore.InternalError()
	}
	return d, nil
}

type mutationReceipt struct {
	InputHash string          `json:"inputHash"`
	Response  json.RawMessage `json:"response"`
}

func digest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func receiptKey(c application.Caller, op string) string {
	identity := c.RequestID
	raw, _ := json.Marshal([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, op, identity})
	return "lyrics:" + digest(raw)
}
func addChanges(commit *repository.CommitRequest, changes []repository.EntityChange) {
	commit.Entities = append(commit.Entities, changes...)
	for _, v := range changes {
		commit.ChangeLog = append(commit.ChangeLog, repository.ChangeLogEntry{Collection: v.Collection, ID: v.ID, Value: v.Value, Delete: v.Delete})
	}
}
func (s *Service) mutate(ctx context.Context, c application.Caller, op string, q any, fn func(repository.Snapshot) (any, []repository.EntityChange, error)) (json.RawMessage, error) {
	if c.RequestID == "" {
		return nil, apicore.InvalidRequest()
	}
	b, e := json.Marshal(q)
	if e != nil {
		return nil, apicore.InvalidRequest()
	}
	hash := digest(b)
	key := receiptKey(c, op)
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return nil, publicError(e)
		}
		receipt, exists := snap.Receipt(key)
		if snap.Err() != nil {
			snap.Close()
			return nil, apicore.InternalError()
		}
		if exists {
			snap.Close()
			var saved mutationReceipt
			if json.Unmarshal(receipt.Response, &saved) != nil {
				return nil, apicore.InternalError()
			}
			if saved.InputHash != hash {
				return nil, apicore.PreconditionFailed()
			}
			return saved.Response, nil
		}
		response, changes, e := fn(snap)
		revision := snap.Revision()
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return nil, publicError(e)
		}
		if readErr != nil {
			return nil, publicError(readErr)
		}
		raw, e := json.Marshal(response)
		if e != nil {
			return nil, apicore.InternalError()
		}
		saved, _ := json.Marshal(mutationReceipt{InputHash: hash, Response: raw})
		expires := s.options.Clock().Add(24 * time.Hour)
		// Never replay an export receipt after its download authority expires.
		if descriptor, ok := response.(api.TextAssetDescriptor); ok {
			expires = descriptor.Lease.ExpiresAt
		}
		commit := repository.CommitRequest{ExpectedRevision: revision, Receipts: []repository.Receipt{{Key: key, Response: saved, ExpiresAt: expires}}}
		addChanges(&commit, changes)
		_, e = s.options.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return raw, publicError(e)
	}
	return nil, apicore.ResourceBusy()
}
func (s *Service) ExportLyrics(ctx context.Context, c application.Caller, q api.ExportLyricsRequest) (api.TextAssetDescriptor, error) {
	var out api.TextAssetDescriptor
	if e := s.validate("ExportLyricsRequest", q); e != nil {
		return out, e
	}
	if s.options.Assets == nil {
		return out, apicore.DependencyUnavailable()
	}
	if q.Query != nil && (q.Query.Cursor != nil || q.Query.Filter != nil || q.Query.Sort != nil || q.Query.Limit != nil) {
		return out, apicore.InvalidRequest()
	}
	raw, e := s.mutate(ctx, c, "exportLyrics", q, func(snap repository.Snapshot) (any, []repository.EntityChange, error) {
		if _, e := s.options.Tracks.Lookup(snap, q.Path.Id); e != nil {
			return nil, nil, e
		}
		d, e := readDocument(snap, q.Path.Id)
		if e != nil {
			return nil, nil, e
		}
		if q.Query != nil && q.Query.SnapshotRevision != nil && *q.Query.SnapshotRevision != d.Revision {
			e := apicore.RevisionConflict()
			e.CurrentRevision = d.Revision
			return nil, nil, e
		}
		if !d.Available {
			return nil, nil, apicore.NotFound()
		}
		text, e := render(d)
		if e != nil {
			return nil, nil, e
		}
		contentType := "text/plain; charset=utf-8"
		if d.Format != nil && *d.Format == "vtt" {
			contentType = "text/vtt; charset=utf-8"
		}
		if d.Format != nil && *d.Format == "srt" {
			contentType = "application/x-subrip; charset=utf-8"
		}
		hash := digest([]byte(text))
		asset := api.Asset{AssetId: "ast_" + hash[:32], Sha256: hash, ByteSize: strconv.Itoa(len(text)), ContentType: contentType}
		lease, e := s.options.Assets.Prepare(ctx, c, asset, []byte(text))
		if e != nil {
			return nil, nil, e
		}
		descriptor := api.TextAssetDescriptor{AssetId: asset.AssetId, ContentType: contentType, Lease: lease}
		if e = s.validate("TextAssetDescriptor", descriptor); e != nil {
			return nil, nil, apicore.InternalError()
		}
		if lease.AssetId != asset.AssetId || lease.Etag != `"`+asset.Sha256+`"` {
			return nil, nil, apicore.InternalError()
		}
		b, _ := json.Marshal(asset)
		return descriptor, []repository.EntityChange{{Collection: storage.Assets, ID: asset.AssetId, Value: b}}, nil
	})
	if e != nil {
		return out, e
	}
	if json.Unmarshal(raw, &out) != nil {
		return out, apicore.InternalError()
	}
	return out, nil
}
