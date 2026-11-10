package server

import (
	"net/http"
	"slices"

	"ux-music-sidecar/api/generated/registry"
)

// lanPresentPaths and lanAbsentPaths classify contract paths by whether the LAN
// transport registers them. A path that only local transports expose is absent on LAN.
var lanPresentPaths, lanAbsentPaths = lanPathSets()

func lanPathSets() (*http.ServeMux, *http.ServeMux) {
	present, absent := http.NewServeMux(), http.NewServeMux()
	seenPresent, seenAbsent := map[string]bool{}, map[string]bool{}
	noop := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, op := range registry.Operations {
		if slices.Contains(op.Transports, registry.LAN) {
			if !seenPresent[op.Path] {
				seenPresent[op.Path] = true
				present.Handle(op.Path, noop)
			}
			continue
		}
		if !seenAbsent[op.Path] {
			seenAbsent[op.Path] = true
			absent.Handle(op.Path, noop)
		}
	}
	return present, absent
}

// lanOperationAbsent reports whether r names a contract operation that the LAN
// transport does not expose, regardless of method.
func lanOperationAbsent(r *http.Request) bool {
	if _, pattern := lanPresentPaths.Handler(r); pattern != "" {
		return false
	}
	_, pattern := lanAbsentPaths.Handler(r)
	return pattern != ""
}

// LAN contract operations select their own authentication and transport policy.
func routeLANContract(contract, legacy http.Handler) http.Handler {
	mux := http.NewServeMux()
	for _, op := range registry.Operations {
		if !slices.Contains(op.Transports, registry.LAN) {
			continue
		}
		mux.HandleFunc(op.Method+" "+op.Path, func(w http.ResponseWriter, r *http.Request) {
			// ServeMux also matches HEAD to GET; the contract requires an exact method.
			if r.Method != op.Method {
				legacy.ServeHTTP(w, r)
				return
			}
			contract.ServeHTTP(w, r)
		})
	}
	mux.Handle("/", legacy)
	return mux
}
