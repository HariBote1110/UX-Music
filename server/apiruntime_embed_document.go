package server

import (
	"net"
	"net/http"
	"time"
	"ux-music-sidecar/internal/apicore"
)

// The listener serves only opaque session paths, never arbitrary video IDs.
// The caller holds mu when creating or closing the server.
func (s *runtimeEmbed) startDocumentServer() error {
	if s.closed {
		return apicore.Cancelled()
	}
	if s.documentServer != nil {
		return nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return apicore.DependencyUnavailable()
	}
	s.documentOrigin = "http://" + listener.Addr().String()
	s.documentDone = make(chan struct{})
	s.documentServer = &http.Server{Handler: http.HandlerFunc(s.serveDocument), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	server, done := s.documentServer, s.documentDone
	go func() { defer close(done); _ = server.Serve(listener) }()
	return nil
}
func (s *runtimeEmbed) serveDocument(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Copy the matching session out under the lock; the snapshot lookup and
	// the response write run unlocked so a stalled client cannot block
	// close() (which needs s.mu) and hang shutdown.
	s.mu.Lock()
	origin := s.documentOrigin
	var matched *runtimeEmbedSession
	for _, session := range s.sessions {
		if session.path == r.URL.Path && s.clock().Before(session.descriptor.ExpiresAt) {
			found := session
			matched = &found
			break
		}
	}
	s.mu.Unlock()
	if "http://"+r.Host != origin || (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.RawQuery != "" || matched == nil {
		http.NotFound(w, r)
		return
	}
	session := *matched
	snapshot, err := s.runtime.Playback.OfflineSnapshot(r.Context(), session.playback)
	if err != nil || snapshot.Session.State != "open" || snapshot.Session.EngineInstanceId == nil || *snapshot.Session.EngineInstanceId != session.descriptor.EngineInstanceId || snapshot.Session.AuthorityEpoch != session.descriptor.AuthorityEpoch || snapshot.Runtime.AttachmentId == nil || *snapshot.Runtime.AttachmentId != session.attachment {
		http.NotFound(w, r)
		return
	}
	page, err := buildEmbedPageHTML(session.descriptor.OfficialVideoId)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(page))
	}
}
func (s *runtimeEmbed) close() {
	s.mu.Lock()
	s.closed = true
	server, done := s.documentServer, s.documentDone
	s.sessions = map[string]runtimeEmbedSession{}
	s.mu.Unlock()
	if server != nil {
		_ = server.Close()
		<-done
	}
}
