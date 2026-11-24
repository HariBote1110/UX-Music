// Package migration converts legacy files once, without changing their contents.
package migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

const SchemaVersion = 1

func schemaFor(collection string) string { return storage.Schemas[collection] }

// Result contains a prospective transaction, or the stored summary and mappings
// on a re-run. Re-runs leave Entities, Appends and Receipts empty.
// Plan never writes files or secrets.
// Secret references in a plan are placeholders, replaced by Apply's SecretStore.
type Result struct {
	Entities       []repository.EntityChange
	Appends        []repository.AppendRecord
	Receipts       []repository.Receipt
	Issues         []apitypes.MigrationIssue
	IDMappings     map[string]string
	Migration      apitypes.MigrationCommit
	Revision       string
	BackupRef      string
	AlreadyApplied bool
	inputs         map[string][]byte
	secrets        map[string][]byte
}

// Migrator allows bootstrap to inject its shared credential store and clock.
// The package-level Apply uses a file SecretStore in backupDir/.secrets.
type Migrator struct {
	Secrets repository.SecretStore
	Now     func() time.Time
	// OutputIDs is supplied by the host audio adapter; browser device IDs are
	// not assumed to identify native outputs.
	OutputIDs map[string]string
}

func Plan(ctx context.Context, legacyDir string) (*Result, error) {
	return (Migrator{}).Plan(ctx, legacyDir)
}
func Apply(ctx context.Context, repo repository.Repository, legacyDir, backupDir string) (*Result, error) {
	return (Migrator{}).Apply(ctx, repo, legacyDir, backupDir)
}
func (m Migrator) Plan(ctx context.Context, legacyDir string) (*Result, error) {
	inputs, err := readInputs(ctx, legacyDir)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if m.Now != nil {
		now = m.Now().UTC()
	}
	r := &Result{inputs: inputs, secrets: map[string][]byte{}, Issues: []apitypes.MigrationIssue{}, IDMappings: map[string]string{}}
	r.Migration = apitypes.MigrationCommit{InputDigest: digestInputs(inputs), SchemaVersion: SchemaVersion, CompletedAt: now}
	r.Migration.MigrationId = "migration_" + r.Migration.InputDigest
	p := &planner{result: r, dir: legacyDir, outputIDs: m.OutputIDs, roots: map[string]any{}, tracks: map[string]*apitypes.Track{}, songs: map[string]map[string]any{}, paths: map[string][]string{}, matches: map[string][]string{}, replicas: map[string][]string{}, albumKeys: map[string]string{}, playlistKeys: map[string]string{}}
	for _, name := range sortedKeys(inputs) {
		if filepath.Ext(name) != ".json" || strings.Contains(name, "/") || len(bytes.TrimSpace(inputs[name])) == 0 {
			continue
		}
		var value any
		dec := json.NewDecoder(bytes.NewReader(inputs[name]))
		dec.UseNumber()
		if err = dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("read legacy %s: %w", name, err)
		}
		if dec.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("read legacy %s: trailing JSON", name)
		}
		p.roots[strings.TrimSuffix(name, ".json")] = value
	}
	for _, name := range []string{"settings", "playcounts", "playcounts-base", "playcounts-base-migration", "analysed-queue", "sync-remote-catalog", "collection-shuffle", "playlist-order"} {
		if v, ok := p.roots[name]; ok {
			if _, ok := v.(map[string]any); !ok {
				return nil, fmt.Errorf("legacy %s must be an object", name)
			}
		}
	}
	for _, name := range []string{"library", "sync-play-events"} {
		if v, ok := p.roots[name]; ok {
			if _, ok := v.([]any); !ok {
				return nil, fmt.Errorf("legacy %s must be an array", name)
			}
		}
	}
	if err = p.settings(); err != nil {
		return nil, err
	}
	if err = p.library(ctx); err != nil {
		return nil, err
	}
	if err = p.history(ctx); err != nil {
		return nil, err
	}
	p.playlists()
	p.lyrics()
	p.collectionPreferences()
	p.selectionStatistics()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	r.Migration.Issues = r.Issues
	r.refreshMarker()
	return r, nil
}

func (m Migrator) Apply(ctx context.Context, repo repository.Repository, legacyDir, backupDir string) (*Result, error) {
	// Snapshot first: a concurrent write while files are read must conflict.
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	revision := snap.Revision()
	inputs, err := readInputs(ctx, legacyDir)
	if err != nil {
		return nil, err
	}
	var markers []repository.Entity
	for after := ""; ; {
		page, next := snap.List(storage.Migrations, repository.ListOptions{After: after})
		markers = append(markers, page...)
		if next == "" {
			break
		}
		after = next
	}
	if err = snap.Err(); err != nil {
		return nil, err
	}
	for _, marker := range markers {
		var old apitypes.MigrationCommit
		if err = json.Unmarshal(marker.Value, &old); err != nil {
			return nil, fmt.Errorf("read migration marker: %w", err)
		}
		if old.SchemaVersion != SchemaVersion || old.InputDigest != digestInputs(inputs) {
			return nil, errors.New("legacy input or schema differs from completed migration")
		}
		existing := &Result{Migration: old, Issues: old.Issues, IDMappings: map[string]string{}, Revision: old.AppliedRevision, BackupRef: old.BackupRef, AlreadyApplied: true}
		for after := ""; ; {
			rows, next := snap.List(storage.MigrationIDMappings, repository.ListOptions{After: after})
			for _, row := range rows {
				var mapping apitypes.MigrationIdMapping
				if err = json.Unmarshal(row.Value, &mapping); err != nil {
					return nil, fmt.Errorf("read migration mapping: %w", err)
				}
				if mapping.MigrationId == old.MigrationId {
					existing.IDMappings[mapping.Kind+":"+mapping.LegacyKey] = mapping.NewId
				}
			}
			if next == "" {
				break
			}
			after = next
		}
		if err = snap.Err(); err != nil {
			return nil, err
		}
		return existing, nil
	}
	r, err := m.Plan(ctx, legacyDir)
	if err != nil {
		return nil, err
	}
	if r.Migration.InputDigest != digestInputs(inputs) {
		return nil, errors.New("legacy inputs changed while planning migration")
	}
	// Avoid overwriting entities from a store that has already entered the new era.
	for _, e := range r.Entities {
		if _, ok := snap.Get(e.Collection, e.ID); ok {
			return nil, fmt.Errorf("migration destination already exists: %s/%s", e.Collection, e.ID)
		}
	}
	if err = snap.Err(); err != nil {
		return nil, err
	}
	r.BackupRef = filepath.Join(backupDir, r.Migration.MigrationId)
	if err = backupInputs(ctx, r.inputs, r.BackupRef, legacyDir); err != nil {
		return nil, err
	}
	secrets := m.Secrets
	if len(r.secrets) > 0 && secrets == nil {
		secrets, err = repository.OpenFileSecretStore(filepath.Join(backupDir, ".secrets"))
		if err != nil {
			return nil, err
		}
	}
	var written []repository.SecretRef
	cleanup := func() {
		for _, ref := range written {
			_ = secrets.Delete(context.WithoutCancel(ctx), ref)
		}
	}
	for _, key := range sortedKeys(r.secrets) {
		ref, putErr := secrets.Put(ctx, r.secrets[key])
		if putErr != nil {
			cleanup()
			return nil, putErr
		}
		written = append(written, ref)
		for i := range r.Entities {
			e := &r.Entities[i]
			if e.Collection == storage.Credentials && e.ID == key {
				var credential apitypes.CredentialRecord
				if err = json.Unmarshal(e.Value, &credential); err != nil {
					cleanup()
					return nil, err
				}
				credential.SecretRef = string(ref)
				e.Value = encode(credential)
			}
		}
	}
	// Re-read the inputs before committing: a legacy file changed after
	// planning must not be committed from the stale plan, because the stored
	// digest would then permanently block migrating the newer content.
	fresh, err := readInputs(ctx, legacyDir)
	if err != nil {
		cleanup()
		return nil, err
	}
	if digestInputs(fresh) != r.Migration.InputDigest {
		cleanup()
		return nil, errors.New("legacy inputs changed while applying migration")
	}
	numericRevision, err := strconv.ParseUint(revision, 10, 64)
	if err != nil || numericRevision == ^uint64(0) {
		cleanup()
		return nil, errors.New("invalid or exhausted repository revision")
	}
	r.Revision = strconv.FormatUint(numericRevision+1, 10)
	r.refreshMarker()
	logs := make([]repository.ChangeLogEntry, 0, len(r.Entities))
	for _, e := range r.Entities {
		logs = append(logs, repository.ChangeLogEntry{Collection: e.Collection, ID: e.ID, Value: e.Value})
	}
	commit, err := repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: r.Entities, ChangeLog: logs, Receipts: r.Receipts, Appends: r.Appends})
	if err != nil {
		// An uncertain post-commit failure must retain potentially referenced secrets.
		check, readErr := repo.Snapshot(context.WithoutCancel(ctx))
		if readErr == nil {
			_, committed := check.Get(storage.Migrations, r.Migration.MigrationId)
			readErr = check.Err()
			check.Close()
			if readErr == nil && !committed {
				cleanup()
			}
		}
		return nil, err
	}
	r.Revision = commit.Revision
	r.secrets = nil
	return r, nil
}

func (r *Result) refreshMarker() {
	entities := make([]repository.EntityChange, 0, len(r.Entities)+len(r.IDMappings))
	for _, e := range r.Entities {
		if e.Collection != storage.Migrations && e.Collection != storage.MigrationIDMappings {
			entities = append(entities, e)
		}
	}
	for _, identity := range sortedKeys(r.IDMappings) {
		kind, key, _ := strings.Cut(identity, ":")
		mapping := apitypes.MigrationIdMapping{MigrationId: r.Migration.MigrationId, Kind: kind, LegacyKey: key, NewId: r.IDMappings[identity]}
		entities = append(entities, repository.EntityChange{Collection: storage.MigrationIDMappings, ID: r.Migration.MigrationId + "/" + identity, Value: encode(mapping)})
	}
	r.Migration.AppliedRevision = r.Revision
	if r.Migration.AppliedRevision == "" {
		r.Migration.AppliedRevision = "0"
	}
	r.Migration.BackupRef = r.BackupRef
	r.Migration.Summary.EntityCounts = map[string]int{storage.Migrations: 1}
	for _, e := range entities {
		r.Migration.Summary.EntityCounts[e.Collection]++
	}
	r.Migration.Summary.HistoryAppends = len(r.Appends)
	r.Migration.Summary.Issues = len(r.Issues)
	r.Entities = append(entities, repository.EntityChange{Collection: storage.Migrations, ID: r.Migration.MigrationId, Value: encode(r.Migration)})
}

func readInputs(ctx context.Context, dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	for _, sub := range []string{"Playlists", "Artworks", "Lyrics"} {
		path := filepath.Join(dir, sub)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("legacy directory is not regular: %s", sub)
		}
		children, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.IsDir() {
				if sub == "Artworks" && child.Name() == "thumbnails" {
					thumbnails, readErr := os.ReadDir(filepath.Join(path, child.Name()))
					if readErr != nil {
						return nil, readErr
					}
					for _, thumbnail := range thumbnails {
						if !thumbnail.IsDir() {
							names = append(names, filepath.Join(sub, child.Name(), thumbnail.Name()))
						}
					}
				}
				continue
			}
			if sub == "Playlists" && !strings.HasSuffix(child.Name(), ".m3u8") {
				continue
			}
			// Every Lyrics/ file is an input, so unsupported kinds are backed up and reported.
			names = append(names, filepath.Join(sub, child.Name()))
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("legacy input is not a regular file: %s", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read legacy %s: %w", name, err)
		}
		out[name] = data
	}
	return out, nil
}
func digestInputs(inputs map[string][]byte) string {
	hash := sha256.New()
	var length [8]byte
	for _, name := range sortedKeys(inputs) {
		binary.BigEndian.PutUint64(length[:], uint64(len(name)))
		hash.Write(length[:])
		hash.Write([]byte(name))
		binary.BigEndian.PutUint64(length[:], uint64(len(inputs[name])))
		hash.Write(length[:])
		hash.Write(inputs[name])
	}
	return hex.EncodeToString(hash.Sum(nil))
}
func backupInputs(ctx context.Context, inputs map[string][]byte, dir, legacyDir string) error {
	dest, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	source, err := filepath.Abs(legacyDir)
	if err != nil {
		return err
	}
	// Dedicated migration subdirectories are not input roots and may live next
	// to legacy files. The source directory itself cannot serve as its backup.
	if dest == source {
		return errors.New("backup must differ from legacy input directory")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, name := range sortedKeys(inputs) {
		if err = ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(dir, name)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err = writeBackupFile(path, inputs[name]); err != nil {
			return err
		}

	}
	// Persist directory entries before publishing the migration marker.
	dirs := map[string]bool{dir: true, filepath.Dir(dir): true}
	for name := range inputs {
		dirs[filepath.Dir(filepath.Join(dir, name))] = true
	}
	for _, path := range sortedKeys(dirs) {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		err = f.Sync()
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
func writeBackupFile(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0400 {
			return fmt.Errorf("unsafe existing backup: %s", path)
		}
		existing, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, data) {
			return fmt.Errorf("backup differs: %s", path)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".migration-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err = temp.Write(data); err != nil {
		return err
	}
	if err = temp.Chmod(0400); err != nil {
		return err
	}
	if err = temp.Sync(); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
func pointer[T any](v T) *T            { return &v }
func objectValue(v any) map[string]any { m, _ := v.(map[string]any); return m }
func arrayValue(v any) []any           { a, _ := v.([]any); return a }
func textValue(v any) string           { s, _ := v.(string); return s }

type planner struct {
	result          *Result
	dir             string
	roots           map[string]any
	tracks          map[string]*apitypes.Track
	songs           map[string]map[string]any
	trackOrder      []string
	paths           map[string][]string
	matches         map[string][]string
	replicas        map[string][]string
	albumKeys       map[string]string
	playlistKeys    map[string]string
	outputIDs       map[string]string
	remoteSnapshots map[string]bool
	written         map[string]bool
	// localDevice is the contract id of this sidecar's own device.
	localDevice string
}

func (p *planner) root(name string) map[string]any { return objectValue(p.roots[name]) }
func (p *planner) add(collection, id string, value any) {
	p.result.Entities = append(p.result.Entities, repository.EntityChange{Collection: collection, ID: id, Value: encode(value)})
}

// addOnce writes a shared entity the first time its collection and ID appear. Tracks
// that share one image produce the same asset and artwork descriptor.
func (p *planner) addOnce(collection, id string, value any) {
	if p.written == nil {
		p.written = map[string]bool{}
	}
	key := collection + "\x00" + id
	if p.written[key] {
		return
	}
	p.written[key] = true
	p.add(collection, id, value)
}
func (p *planner) issue(field, kind string, value any, resolution string) {
	raw := string(encode(value))
	p.result.Issues = append(p.result.Issues, apitypes.MigrationIssue{Field: field, Kind: apitypes.MigrationIssueKind(kind), LegacyValue: &raw, Resolution: resolution})
}
func (p *planner) id(kind, key string) string {
	identity := kind + ":" + key
	if id := p.result.IDMappings[identity]; id != "" {
		return id
	}
	hash := sha256.Sum256([]byte(p.result.Migration.InputDigest + "\x00" + identity))
	id := kind + "_" + hex.EncodeToString(hash[:16])
	p.result.IDMappings[identity] = id
	return id
}
func page(resource string) apitypes.PageRef {
	return apitypes.PageRef{Cursor: "migration:" + resource, Resource: resource, SnapshotRevision: "0"}
}
