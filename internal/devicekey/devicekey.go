// Package devicekey resolves a device id received from a client to the key its
// records are stored under. Records migrated from the legacy app keep the raw
// legacy id as their storage key, while listDevices shows them as dev_<raw>.
package devicekey

import "strings"

// Candidates returns the storage keys an incoming device id may refer to, in
// lookup order: the id itself first, then the id without the dev_ prefix.
func Candidates(id string) []string {
	candidates := []string{id}
	if raw := strings.TrimPrefix(id, "dev_"); raw != id && raw != "" {
		candidates = append(candidates, raw)
	}
	return candidates
}

// Resolve returns the first candidate key for which found reports true.
// ok is false when no candidate exists.
func Resolve(id string, found func(key string) (bool, error)) (key string, ok bool, err error) {
	for _, candidate := range Candidates(id) {
		exists, e := found(candidate)
		if e != nil {
			return "", false, e
		}
		if exists {
			return candidate, true, nil
		}
	}
	return "", false, nil
}
