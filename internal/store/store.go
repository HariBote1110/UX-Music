package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/repository"
)

type Store struct {
	mu   sync.Mutex
	repo repository.Repository
	root string
}

var Instance = &Store{}

// Repository returns the shared store repository. Store.Close owns its lifetime.
func (s *Store) Repository() (repository.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.open(); err != nil {
		return nil, err
	}
	return s.repo, nil
}

func (s *Store) GetPath(name string) string {
	return filepath.Join(config.GetUserDataPath(), name+".json")
}
func (s *Store) open() error {
	root := filepath.Clean(config.GetUserDataPath())
	if s.repo != nil && s.root == root {
		return nil
	}
	if s.repo != nil {
		if err := s.repo.Close(); err != nil {
			return err
		}
		s.repo = nil
	}
	r, err := repository.Open(root, repository.Options{})
	if err != nil {
		return err
	}
	fail := func(err error) error { r.Close(); return err }
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		return fail(err)
	}
	empty := snap.Revision() == "0"
	snap.Close()
	if empty {
		paths, err := filepath.Glob(filepath.Join(root, "*.json"))
		if err != nil {
			return fail(err)
		}
		req := repository.CommitRequest{ExpectedRevision: "0"}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				return fail(err)
			}
			if len(data) == 0 {
				continue
			}
			if !json.Valid(data) {
				return fail(fmt.Errorf("invalid legacy JSON: %s", path))
			}
			req.Entities = append(req.Entities, repository.EntityChange{Collection: "legacy", ID: strings.TrimSuffix(filepath.Base(path), ".json"), Value: data})
		}
		if len(req.Entities) > 0 {
			if _, err = r.Commit(context.Background(), req); err != nil {
				return fail(err)
			}
		}
	}
	s.repo = r
	s.root = root
	return nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.repo == nil {
		return nil
	}
	err := s.repo.Close()
	s.repo = nil
	return err
}
func (s *Store) Load(name string) (interface{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(name)
}

// loadLocked is Load for callers that already hold s.mu.
func (s *Store) loadLocked(name string) (interface{}, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	snap, err := s.repo.Snapshot(context.Background())
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	data, ok := snap.Get("legacy", name)
	if err = snap.Err(); err != nil {
		return nil, err
	}
	if !ok || len(data) == 0 {
		return nil, nil
	}
	var value interface{}
	if err = json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("failed to unmarshal json: %w", err)
	}
	return value, nil
}

// LoadSlice loads `name` and returns its contents as []interface{}.
// Missing or empty stores yield a non-nil empty slice; type mismatches return an error.
func (s *Store) LoadSlice(name string) ([]interface{}, error) {
	raw, err := s.Load(name)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return []interface{}{}, nil
	}
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, fmt.Errorf("store %q: expected []interface{}, got %T", name, raw)
	}
	return arr, nil
}

// LoadMap loads `name` and returns its contents as map[string]interface{}.
// Missing or empty stores yield a non-nil empty map; type mismatches return an error.
func (s *Store) LoadMap(name string) (map[string]interface{}, error) {
	raw, err := s.Load(name)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return map[string]interface{}{}, nil
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("store %q: expected map[string]interface{}, got %T", name, raw)
	}
	return m, nil
}

// validStoreName reports whether name is a plain legacy file name. Save
// mirrors every write to <root>/<name>.json, so a name carrying separators
// or parent references would escape the user-data directory.
func validStoreName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}

func (s *Store) Save(name string, data interface{}) error {
	if !validStoreName(name) {
		return fmt.Errorf("invalid store name: %q", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(name, data)
}

// saveLocked is Save for callers that already hold s.mu. The name must already
// have been validated by the caller.
func (s *Store) saveLocked(name string, data interface{}) error {
	bytes, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal json: %w", err)
	}
	if err = s.open(); err != nil {
		return err
	}
	result, err := s.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: "legacy", ID: name, Value: bytes}}})
	if err != nil {
		return err
	}
	if err = writeLegacyMirror(filepath.Join(s.root, name+".json"), bytes); err != nil {
		return fmt.Errorf("repository committed at revision %s; legacy mirror: %w", result.Revision, err)
	}
	return nil
}
func writeLegacyMirror(path string, bytes []byte) error {
	// Preserve the legacy file API; reads always use the repository commit.
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".legacy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0644); err != nil {
		return err
	}
	if _, err = f.Write(bytes); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// UpdateMap performs a read-modify-write on the map stored under `name` while
// holding the store lock for the whole sequence, so concurrent updates cannot
// lose each other's changes. mutate receives a shallow copy of the stored map
// (an empty map when the store is missing or empty). The copy is saved only
// when mutate returns changed == true and a nil error; otherwise nothing is
// written. A failed save leaves the repository and the legacy mirror untouched.
func (s *Store) UpdateMap(name string, mutate func(m map[string]interface{}) (changed bool, err error)) error {
	if !validStoreName(name) {
		return fmt.Errorf("invalid store name: %q", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := s.loadLocked(name)
	if err != nil {
		return err
	}
	current := map[string]interface{}{}
	if raw != nil {
		m, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("store %q: expected map[string]interface{}, got %T", name, raw)
		}
		current = m
	}
	working := make(map[string]interface{}, len(current))
	for k, v := range current {
		working[k] = v
	}
	changed, err := mutate(working)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return s.saveLocked(name, working)
}
