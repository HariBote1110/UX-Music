package tlsspike

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const fixture = "../../UX-Music-Mobile/UX-Music-TVTests/Fixtures/relay-sample.aac"

func certificate(t *testing.T) *Identity {
	t.Helper()
	c, e := LoadOrCreate(t.TempDir(), []string{"127.0.0.1", "::1", "music.local"})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestCertificateReload(t *testing.T) {
	d := t.TempDir()
	a, e := LoadOrCreate(d, []string{"127.0.0.1", "::1", "music.local"})
	if e != nil {
		t.Fatal(e)
	}
	b, e := LoadOrCreate(d, nil)
	if e != nil {
		t.Fatal(e)
	}
	if a.Fingerprint != b.Fingerprint || a.HexFingerprint != b.HexFingerprint {
		t.Fatal("unstable pin")
	}
	c := a.Certificate.Leaf
	for _, h := range []string{"localhost", "127.0.0.1", "::1", "music.local"} {
		if e := c.VerifyHostname(h); e != nil {
			t.Fatal(e)
		}
	}
	if c.NotAfter.Sub(c.NotBefore) > 825*24*time.Hour {
		t.Fatal("validity")
	}
	s, e := os.Stat(filepath.Join(d, "key.pem"))
	if e != nil || s.Mode().Perm() != 0600 {
		t.Fatal("key permissions", e)
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	if hex.EncodeToString(sum[:]) != a.HexFingerprint {
		t.Fatal("not SPKI")
	}
}
func pinnedClient(pin string, h2 bool) *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{ForceAttemptHTTP2: h2, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		c := cs.PeerCertificates[0]
		sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
		if hex.EncodeToString(sum[:]) != pin {
			return errors.New("pin mismatch")
		}
		return nil
	}}}}
}
func tlsServer(t *testing.T, h http.Handler, c *Identity) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.EnableHTTP2 = true
	s.TLS = TLSConfig(c)
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}
func TestPinBeforeRequest(t *testing.T) {
	c := certificate(t)
	var calls atomic.Int32
	s := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(204)
	}), c)
	good := pinnedClient(c.HexFingerprint, true)
	defer good.CloseIdleConnections()
	r, e := good.Post(s.URL, "text/plain", strings.NewReader("secret"))
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	if r.TLS.Version != tls.VersionTLS13 || r.ProtoMajor != 2 {
		t.Fatal("TLS/ALPN", r.Proto)
	}
	bad := pinnedClient(strings.Repeat("0", 64), true)
	defer bad.CloseIdleConnections()
	_, e = bad.Post(s.URL, "text/plain", strings.NewReader("secret"))
	if e == nil || calls.Load() != 1 {
		t.Fatal("request reached handler", e, calls.Load())
	}
	roots := x509.NewCertPool()
	roots.AddCert(c.Certificate.Leaf)
	if _, e = c.Certificate.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "localhost"}); e != nil {
		t.Fatal(e)
	}
}
func setup(t *testing.T, now func() time.Time) (*Server, []byte) {
	t.Helper()
	data, e := os.ReadFile(fixture)
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(t.TempDir(), "sample.aac")
	if e = os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	s, e := NewServer(Config{Identity: certificate(t), Token: "test", MediaPath: p, RelayPath: fixture, Now: now})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	return s, data
}
func request(s *Server, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func TestMedia(t *testing.T) {
	s, data := setup(t, nil)
	path := "/v1/assets/a/renditions/r"
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	cases := []struct {
		name, method, ran, none, ifran string
		status                         int
		want                           []byte
	}{
		{"full", "GET", "", "", "", 200, data}, {"head", "HEAD", "", "", "", 200, nil}, {"single", "GET", "bytes=2-9", "", "", 206, data[2:10]}, {"suffix", "GET", "bytes=-7", "", "", 206, data[len(data)-7:]}, {"invalid", "GET", "bytes=999999999-", "", "", 416, nil}, {"malformed", "GET", "bytes=oops", "", "", 416, nil}, {"cached", "GET", "", etag, "", 304, nil}, {"ifrange", "GET", "bytes=2-9", "", etag, 206, data[2:10]}, {"changed", "GET", "bytes=2-9", "", `"old"`, 200, data}, {"multiple", "GET", "bytes=0-1,4-5", "", "", 200, data},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := request(s, tc.method, path, map[string]string{"Authorization": "Bearer test", "Range": tc.ran, "If-None-Match": tc.none, "If-Range": tc.ifran})
			if w.Code != tc.status {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if tc.want != nil && !bytes.Equal(w.Body.Bytes(), tc.want) {
				t.Fatal("body")
			}
			if tc.method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal("HEAD body")
			}
			if w.Header().Get("ETag") != etag {
				t.Fatal("etag")
			}
			if tc.status == 416 && w.Header().Get("Content-Range") != "bytes */"+strconv.Itoa(len(data)) {
				t.Fatal("416 size")
			}
			if tc.status == 200 && w.Header().Get("Content-Length") != strconv.Itoa(len(data)) {
				t.Fatal("length")
			}
			if w.Header().Get("Accept-Ranges") != "bytes" {
				t.Fatal("ranges")
			}
		})
	}
	if w := request(s, "GET", path, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestLease(t *testing.T) {
	now := time.Now()
	s, _ := setup(t, func() time.Time { return now })
	w := request(s, "POST", "/v1/media-leases", map[string]string{"Authorization": "Bearer test"})
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var lease struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &lease); e != nil {
		t.Fatal(e)
	}
	if !lease.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
		t.Fatal("TTL")
	}
	for range 2 {
		if w := request(s, "GET", lease.URL, map[string]string{"Range": "bytes=-10"}); w.Code != 206 {
			t.Fatal(w.Code)
		}
	}
	now = now.Add(5 * time.Minute)
	if w := request(s, "GET", lease.URL, nil); w.Code != 401 {
		t.Fatal("expired", w.Code)
	}
	if w := request(s, "POST", "/v1/media-leases", nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestRelay(t *testing.T) {
	s, data := setup(t, nil)
	frames, e := ParseADTS(data)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(bytes.Join(frames, nil), data) {
		t.Fatal("fixture framing")
	}
	for _, bad := range [][]byte{data[:len(data)-1], {0, 1, 2, 3, 4, 5, 6}} {
		if _, e := ParseADTS(bad); e == nil {
			t.Fatal("invalid ADTS accepted")
		}
	}
	for _, h2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "h1", true: "h2"}[h2], func(t *testing.T) {
			ts := tlsServer(t, s, s.identity)
			client := pinnedClient(s.identity.HexFingerprint, h2)
			defer client.CloseIdleConnections()
			req, _ := http.NewRequest("GET", ts.URL+"/v1/relay/stream", nil)
			req.Header.Set("Authorization", "Bearer test")
			r, e := client.Do(req)
			if e != nil {
				t.Fatal(e)
			}
			defer r.Body.Close()
			if r.ContentLength != -1 || r.Header.Get("Accept-Ranges") != "none" || r.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("stream headers")
			}
			if h2 && r.ProtoMajor != 2 {
				t.Fatal(r.Proto)
			}
			if !h2 && (len(r.TransferEncoding) != 1 || r.TransferEncoding[0] != "chunked") {
				t.Fatal("not chunked")
			}
			var got []byte
			readSmall := func(n int) []byte {
				t.Helper()
				out := make([]byte, n)
				for off := 0; off < n; {
					count, e := io.ReadFull(r.Body, out[off:min(off+3, n)])
					if e != nil {
						t.Fatal(e)
					}
					off += count
				}
				return out
			}
			for range 3 {
				header := readSmall(7)
				size := int(header[3]&3)<<11 | int(header[4])<<3 | int(header[5]>>5)
				got = append(got, header...)
				got = append(got, readSmall(size-7)...)
			}
			parsed, e := ParseADTS(got)
			if e != nil || len(parsed) != 3 {
				t.Fatal("framing", e)
			}
			matched := false
			for i := range frames {
				if bytes.Equal(parsed[0], frames[i]) && bytes.Equal(parsed[1], frames[(i+1)%len(frames)]) && bytes.Equal(parsed[2], frames[(i+2)%len(frames)]) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatal("relay frame sequence has a gap")
			}

		})
	}
	w := request(s, "GET", "/v1/relay/stream", map[string]string{"Authorization": "Bearer test", "Range": "bytes=0-"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"range_not_supported"`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := request(s, "GET", "/v1/relay/stream", nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestSlowSubscriber(t *testing.T) {
	var logs bytes.Buffer
	h := newRelayHub(log.New(&logs, "", 0))
	sub := h.subscribe()
	for i := 0; i <= cap(sub.frames); i++ {
		h.publish([]byte{byte(i)})
	}
	select {
	case <-sub.done:
	default:
		t.Fatal("slow subscriber retained")
	}
	if len(h.subscribers) != 0 || !strings.Contains(logs.String(), "overflow") {
		t.Fatal("overflow not logged/removed")
	}
}

// blockedWriter models a stalled transport without relying on kernel buffer sizes.
type blockedWriter struct {
	header      http.Header
	started     chan struct{}
	interrupted chan struct{}
	once        sync.Once
	writes      atomic.Int32
}

func (w *blockedWriter) Header() http.Header { return w.header }
func (w *blockedWriter) WriteHeader(int)     {}
func (w *blockedWriter) Flush()              {}
func (w *blockedWriter) Write(p []byte) (int, error) {
	w.writes.Add(1)
	w.once.Do(func() { close(w.started) })
	<-w.interrupted
	return 0, os.ErrDeadlineExceeded
}
func (w *blockedWriter) SetWriteDeadline(time.Time) error {
	select {
	case <-w.interrupted:
	default:
		close(w.interrupted)
	}
	return nil
}
func TestSlowTransportDisconnected(t *testing.T) {
	s, data := setup(t, nil)
	frames, e := ParseADTS(data)
	if e != nil {
		t.Fatal(e)
	}
	w := &blockedWriter{header: make(http.Header), started: make(chan struct{}), interrupted: make(chan struct{})}
	req := httptest.NewRequest("GET", "/v1/relay/stream", nil)
	req.Header.Set("Authorization", "Bearer test")
	returned := make(chan struct{})
	go func() { defer close(returned); s.ServeHTTP(w, req) }()
	select {
	case <-w.started:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not start")
	}
	for i := 0; i <= relayBufferFrames; i++ {
		s.hub.publish(frames[i%len(frames)])
	}
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("stalled subscriber not disconnected")
	}
	if w.writes.Load() != 1 {
		t.Fatal("continued with a gap", w.writes.Load())
	}
}
func TestIdentity(t *testing.T) {
	s, _ := setup(t, nil)
	w := request(s, "GET", "/v1/identity", map[string]string{"Authorization": "Bearer test"})
	var body map[string]string
	if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
		t.Fatal(e)
	}
	if w.Code != 200 || body["deviceId"] != s.identity.DeviceID || body["fingerprint"] != s.identity.Fingerprint {
		t.Fatal(w.Code, body)
	}
}

func TestTLS12Rejected(t *testing.T) {
	c := certificate(t)
	var calls atomic.Int32
	ts := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }), c)
	conn, e := tls.Dial("tcp", strings.TrimPrefix(ts.URL, "https://"), &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12})
	if conn != nil {
		conn.Close()
	}
	if e == nil || calls.Load() != 0 {
		t.Fatal("TLS 1.2 accepted", e)
	}
}
