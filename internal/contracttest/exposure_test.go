package contracttest

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/server"
)

func TestExposureParity(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{Headless: true})
			e := newEndpoint(t, f, tr)
			caps := invoke[api.Capabilities](t, e, "getCapabilities", map[string]any{})
			exposed := map[string]bool{}
			for _, op := range caps.Operations {
				exposed[string(op.OperationId)] = op.Available
			}
			for _, id := range []string{"createPlaybackSession", "commandPlayback", "reportPlaybackEngine", "resolveMedia", "inspectMedia", "readMedia", "createOfflinePlaybackPlan", "getOfflinePlaybackPlan", "listOfflinePlanEntries", "listOfflinePlanTransitions", "ackOfflinePlaybackPlan", "activateOfflinePlaybackPlan", "retireOfflinePlaybackPlan"} {
				if allows(t, tr, id) && !exposed[id] {
					t.Errorf("wired operation unavailable: %s", id)
				}
			}
			if caps.Limits.MaxOfflineBytes != "10737418240" {
				t.Fatalf("offline limit=%s", caps.Limits.MaxOfflineBytes)
			}
			want, got := []string{}, []string{}
			routeSet := map[string]bool{}
			if tr == lan {
				router, ok := f.runtime.LANHandler().(*apihttp.Router)
				if !ok {
					t.Fatal("LAN handler does not expose routes")
				}
				for _, route := range router.Routes() {
					routeSet[route] = true
				}
			}
			for _, op := range registry.Operations {
				allowed := slices.Contains(op.Transports, tr.projection())
				if allowed {
					want = append(want, op.ID)
				}
				reachable := false
				switch tr {
				case lan:
					reachable = routeSet[op.Method+" "+op.Path]
				case ipc:
					path, _ := requestURL(t, op, []byte(`{}`))
					status, _ := probeRoute(t, e, op.ID, op.Method, path)
					reachable = status != http.StatusNotFound && status != http.StatusMethodNotAllowed
					if !reachable {
						// A reachable getJob may legitimately return not_found.
						// Inspect the actual router's method inventory in that case.
						inventoryStatus, allow := probeRoute(t, e, "", "OPTIONS", path)
						reachable = inventoryStatus == http.StatusMethodNotAllowed && slices.Contains(strings.Split(allow, ", "), op.Method)
						if reachable && status == http.StatusMethodNotAllowed {
							t.Errorf("route inventory advertises an absent handler: %s", op.ID)
						}
					}
				default:
					reachable = e.call(t, op.ID, "exposure-"+op.ID, []byte(`{}`)).code() != "not_found"
				}
				if reachable {
					got = append(got, op.ID)
				}
				if tr == lan && (!allowed || slices.Contains(op.Scopes, "local") || slices.Contains(op.Scopes, "devices.manage")) {
					if reachable {
						t.Errorf("local operation leaked to LAN: %s", op.ID)
					}
					// Check the real handler as well as its route inventory.
					r := e.call(t, op.ID, "isolation-"+op.ID, []byte(`{}`))
					requireCode(t, r, "not_found")
					if r.Class != 4 {
						t.Errorf("LAN isolation class for %s: %d", op.ID, r.Class)
					}
				}
			}
			slices.Sort(got)
			slices.Sort(want)
			missing, unexpected := []string{}, []string{}
			for _, id := range want {
				if !slices.Contains(got, id) {
					missing = append(missing, id)
				}
			}
			for _, id := range got {
				if !slices.Contains(want, id) {
					unexpected = append(unexpected, id)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("reachable operationIds: missing=%v unexpected=%v", missing, unexpected)
			}
		})
	}
}

func probeRoute(t *testing.T, e *endpoint, id, method, path string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, e.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer contract")
	req.Header.Set("X-Request-Id", "exposure-http-"+method)
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	validateHTTPResponse(t, id, res.StatusCode, raw)
	return res.StatusCode, res.Header.Get("Allow")
}
