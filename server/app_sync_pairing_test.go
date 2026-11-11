package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"ux-music-sidecar/internal/store"
)

func TestDeviceAuthMiddlewareRequiresTokenForLibraryEvents(t *testing.T) {
	newTempSyncStore(t)
	token := ensureDeviceAuthToken("macbook-air")
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	handler := deviceAuthMiddleware(next)

	missing := httptest.NewRecorder()
	handler.ServeHTTP(missing, httptest.NewRequest(http.MethodPost, "/v1/sync/library/events", nil))
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthorised without token, got %d", missing.Code)
	}

	withToken := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/sync/library/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(withToken, req)
	if withToken.Code != http.StatusAccepted {
		t.Fatalf("expected request with token to pass, got %d", withToken.Code)
	}
}

func TestDeviceAuthMiddlewareSharesOneTokenAcrossSyncAndRemoteRoutes(t *testing.T) {
	newTempSyncStore(t)
	token := ensureDeviceAuthToken("macbook-air")
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	handler := deviceAuthMiddleware(next)

	syncReq := httptest.NewRequest(http.MethodPost, "/v1/sync/library/events", nil)
	syncReq.Header.Set("Authorization", "Bearer "+token)
	syncRec := httptest.NewRecorder()
	handler.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusAccepted {
		t.Fatalf("expected device token to pass sync route, got %d", syncRec.Code)
	}

	remoteReq := httptest.NewRequest(http.MethodGet, "/v1/remote/songs", nil)
	remoteReq.Header.Set("Authorization", "Bearer "+token)
	remoteRec := httptest.NewRecorder()
	handler.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusAccepted {
		t.Fatalf("expected the same device token to pass the remote route, got %d", remoteRec.Code)
	}
}

// corruptSyncToken は文字数を保ったまま末尾 1 文字だけ差し替えた別トークンを返す。
// deviceTokenIsValid は長さが違うと ConstantTimeCompare まで到達しないため、
// 拒否経路を実際に踏ませるには同じ長さの誤りトークンが必要。
func corruptSyncToken(token string) string {
	if token == "" {
		return "x"
	}
	replacement := byte('a')
	if token[len(token)-1] == 'a' {
		replacement = 'b'
	}
	return token[:len(token)-1] + string(replacement)
}

func TestDeviceAuthMiddlewareRejectsWrongSyncToken(t *testing.T) {
	newTempSyncStore(t)
	valid := ensureDeviceAuthToken("macbook-air")
	wrong := corruptSyncToken(valid)
	if len(wrong) != len(valid) || wrong == valid {
		t.Fatalf("test setup: wrong token must be same length and different: valid=%q wrong=%q", valid, wrong)
	}
	nextCalled := false
	handler := deviceAuthMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusAccepted)
	}))

	cases := []struct {
		name    string
		prepare func(*http.Request)
	}{
		{name: "bearer", prepare: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+wrong) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nextCalled = false
			req := httptest.NewRequest(http.MethodPost, "/v1/sync/library/events", nil)
			tc.prepare(req)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401 for wrong sync token, got %d", rec.Code)
			}
			if nextCalled {
				t.Fatal("wrong sync token reached the protected handler")
			}
		})
	}
}

func TestDeviceAuthMiddlewareRejectsTokenOfUnpairedSyncDevice(t *testing.T) {
	newTempSyncStore(t)
	// dev_paired だけをペアリング済みにし、別デバイス用に発行された形式的に正しい
	// トークンを提示する。ストアの tokens マップに載っていないので拒否されるはず。
	paired := ensureDeviceAuthToken("dev_paired")
	unpaired := generateAuthToken()
	if unpaired == paired {
		t.Fatalf("test setup: unpaired token collided with the paired one")
	}
	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	tokens, _ := settings[deviceAuthTokensSettingsKey].(map[string]interface{})
	if _, exists := tokens["dev_unpaired"]; exists {
		t.Fatalf("test setup: dev_unpaired must not be stored, got %#v", tokens)
	}

	nextCalled := false
	handler := deviceAuthMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusAccepted)
	}))
	req := httptest.NewRequest(http.MethodPost, "/v1/sync/library/events", nil)
	req.Header.Set("Authorization", "Bearer "+unpaired)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unpaired device token, got %d", rec.Code)
	}
	if nextCalled {
		t.Fatal("unpaired device token reached the protected handler")
	}
}
