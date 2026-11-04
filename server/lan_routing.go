package server

import (
	"net/http"
	"slices"

	"ux-music-sidecar/api/generated/registry"
)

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
