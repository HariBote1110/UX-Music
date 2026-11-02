package tlsspike

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const mediaRoute = "/v1/assets/a/renditions/r"
const frameDuration = time.Second * 1024 / 44100
const relayBufferFrames = int((2*time.Second + frameDuration - 1) / frameDuration)

type Config struct {
	Identity                    *Identity
	Token, MediaPath, RelayPath string
	Now                         func() time.Time
	Logger                      *log.Logger
}
type Server struct {
	identity                     *Identity
	token                        string
	media                        []byte
	mediaName, contentType, etag string
	now                          func() time.Time
	leaseMu                      sync.Mutex
	leases                       map[string]time.Time
	hub                          *relayHub
	cancel                       context.CancelFunc
	finished                     chan struct{}
}

func RandomToken() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func NewServer(c Config) (*Server, error) {
	if c.Identity == nil || c.Token == "" {
		return nil, errors.New("identity and token required")
	}
	media, e := os.ReadFile(c.MediaPath)
	if e != nil {
		return nil, e
	}
	relay, e := os.ReadFile(c.RelayPath)
	if e != nil {
		return nil, e
	}
	frames, e := ParseADTS(relay)
	if e != nil {
		return nil, e
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Logger == nil {
		c.Logger = log.Default()
	}
	sum := sha256.Sum256(media)
	ct := mime.TypeByExtension(filepath.Ext(c.MediaPath))
	if ct == "" {
		ct = http.DetectContentType(media)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{identity: c.Identity, token: c.Token, media: media, mediaName: filepath.Base(c.MediaPath), contentType: ct, etag: `"` + hex.EncodeToString(sum[:]) + `"`, now: c.Now, leases: make(map[string]time.Time), hub: newRelayHub(c.Logger), cancel: cancel, finished: make(chan struct{})}
	go func() {
		defer close(s.finished)
		ticker := time.NewTicker(frameDuration)
		defer ticker.Stop()
		i := 0
		for {
			select {
			case <-ctx.Done():
				s.hub.close()
				return
			case <-ticker.C:
				s.hub.publish(frames[i])
				i = (i + 1) % len(frames)
			}
		}
	}()
	return s, nil
}
func (s *Server) Close() { s.cancel(); <-s.finished }
func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func failure(w http.ResponseWriter, status int, code string) {
	jsonResponse(w, status, map[string]string{"code": code})
}
func (s *Server) authorised(r *http.Request) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.token)) == 1
}
func (s *Server) mediaAuthorised(r *http.Request) bool {
	if s.authorised(r) {
		return true
	}
	s.leaseMu.Lock()
	defer s.leaseMu.Unlock()
	exp, ok := s.leases[r.URL.Query().Get("lease")]
	return ok && s.now().Before(exp)
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == mediaRoute && (r.Method == "GET" || r.Method == "HEAD") {
		if !s.mediaAuthorised(r) {
			failure(w, 401, "unauthorised")
			return
		}
		s.serveMedia(w, r)
		return
	}
	if !s.authorised(r) {
		failure(w, 401, "unauthorised")
		return
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/v1/identity":
		jsonResponse(w, 200, map[string]string{"deviceId": s.identity.DeviceID, "fingerprint": s.identity.Fingerprint})
	case r.Method == "POST" && r.URL.Path == "/v1/media-leases":
		token, e := RandomToken()
		if e != nil {
			failure(w, 500, "random_failed")
			return
		}
		now := s.now()
		exp := now.Add(5 * time.Minute)
		s.leaseMu.Lock()
		for k, v := range s.leases {
			if !now.Before(v) {
				delete(s.leases, k)
			}
		}
		s.leases[token] = exp
		s.leaseMu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"url": mediaRoute + "?lease=" + token, "expiresAt": exp})
	case r.Method == "GET" && r.URL.Path == "/v1/relay/stream":
		s.serveRelay(w, r)
	default:
		failure(w, 404, "not_found")
	}
}
func (s *Server) serveMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", s.contentType)
	w.Header().Set("ETag", s.etag)
	w.Header().Set("Accept-Ranges", "bytes")
	// A multipart response is intentionally outside the spike contract.
	if strings.Contains(r.Header.Get("Range"), ",") {
		r = r.Clone(r.Context())
		r.Header.Del("Range")
	}
	// Preserve rendition validators on ServeContent's 416 error path.
	rec := &mediaWriter{ResponseWriter: w, etag: s.etag, size: len(s.media)}
	http.ServeContent(rec, r, s.mediaName, time.Time{}, bytes.NewReader(s.media))
}

type mediaWriter struct {
	http.ResponseWriter
	etag string
	size int
}

func (w *mediaWriter) WriteHeader(status int) {
	if status == 416 {
		w.Header().Set("ETag", w.etag)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", "bytes */"+strconv.Itoa(w.size))
	}
	w.ResponseWriter.WriteHeader(status)
}

// ParseADTS accepts complete AAC-LC, 44.1 kHz stereo frames, including CRC headers.
// Each returned slice refers to the immutable input buffer.
func ParseADTS(data []byte) ([][]byte, error) {
	var frames [][]byte
	for off := 0; off < len(data); {
		b := data[off:]
		if len(b) < 7 || b[0] != 0xff || b[1]&0xf6 != 0xf0 {
			return nil, fmt.Errorf("invalid ADTS header at %d", off)
		}
		size := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
		header := 7
		if b[1]&1 == 0 {
			header = 9
		}
		channels := int(b[2]&1)<<2 | int(b[3]>>6)
		if b[2]>>6 != 1 || (b[2]>>2)&15 != 4 || channels != 2 || b[6]&3 != 0 || size < header || size > len(b) {
			return nil, fmt.Errorf("unsupported or truncated ADTS frame at %d", off)
		}
		frames = append(frames, b[:size])
		off += size
	}
	if len(frames) == 0 {
		return nil, errors.New("empty ADTS stream")
	}
	return frames, nil
}

type subscriber struct {
	frames chan []byte
	done   chan struct{}
}
type relayHub struct {
	mu          sync.Mutex
	subscribers map[*subscriber]struct{}
	logger      *log.Logger
}

func newRelayHub(logger *log.Logger) *relayHub {
	return &relayHub{subscribers: make(map[*subscriber]struct{}), logger: logger}
}
func (h *relayHub) subscribe() *subscriber {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &subscriber{frames: make(chan []byte, relayBufferFrames), done: make(chan struct{})}
	h.subscribers[s] = struct{}{}
	return s
}
func (h *relayHub) unsubscribe(s *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subscribers[s]; ok {
		delete(h.subscribers, s)
		close(s.done)
	}
}
func (h *relayHub) publish(frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscribers {
		select {
		case s.frames <- frame:
		default:
			delete(h.subscribers, s)
			close(s.done)
			h.logger.Printf("relay subscriber disconnected: buffer overflow (%d frames)", cap(s.frames))
		}
	}
}
func (h *relayHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscribers {
		delete(h.subscribers, s)
		close(s.done)
	}
}
func (s *Server) serveRelay(w http.ResponseWriter, r *http.Request) {
	if _, ok := r.Header["Range"]; ok {
		failure(w, 400, "range_not_supported")
		return
	}
	w.Header().Set("Content-Type", "audio/aac")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Accept-Ranges", "none")
	sub := s.hub.subscribe()
	defer s.hub.unsubscribe(sub)
	control := http.NewResponseController(w)
	// Unblock a stalled transport when this subscriber overflows or is cancelled.
	done := make(chan struct{})
	watcherExited := make(chan struct{})
	defer func() { close(done); <-watcherExited }()
	go func() {
		defer close(watcherExited)
		select {
		case <-sub.done:
		case <-r.Context().Done():
		case <-done:
			return
		}
		_ = control.SetWriteDeadline(time.Now())
	}()
	if e := control.Flush(); e != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.done:
			panic(http.ErrAbortHandler)
		case frame := <-sub.frames:
			select {
			case <-sub.done:
				panic(http.ErrAbortHandler)
			default:
			}
			if _, e := w.Write(frame); e != nil {
				return
			}
			if e := control.Flush(); e != nil {
				return
			}
		}
	}
}
