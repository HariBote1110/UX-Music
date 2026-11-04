package events

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"ux-music-sidecar/internal/apicore"
)

var processKeyOnce sync.Once
var processKey []byte
var processKeyError error

func cursorKey() ([]byte, error) {
	processKeyOnce.Do(func() { processKey = make([]byte, 32); _, processKeyError = rand.Read(processKey) })
	return processKey, processKeyError
}

type cursorData struct {
	Position string `json:"position,omitempty"`
	Epoch    string `json:"epoch"`
	Sequence string `json:"sequence"`
	Binding  string `json:"binding"`
	IssuedAt int64  `json:"issuedAt"`
}

func sortedSet(v []string) []string {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
func binding(r SubscribeRequest) string {
	scopes := make([]string, 0, len(r.Principal.Scopes))
	for s := range r.Principal.Scopes {
		scopes = append(scopes, s)
	}
	lanes := make([]string, len(r.Lanes))
	for i, l := range r.Lanes {
		lanes[i] = string(l)
	}
	raw, _ := json.Marshal(struct {
		Kind                       apicore.PrincipalKind
		Device, Generation, Engine string
		Topics, Lanes, Scopes      []string
	}{r.Principal.Kind, r.Principal.DeviceID, r.Principal.CredentialGeneration, r.EngineInstanceID, sortedSet(r.Topics), sortedSet(lanes), sortedSet(scopes)})
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func (b *Broker) cursor(sequence uint64, key string) string {
	watermark := sequence
	if b.options.ChangeLogWatermark {
		watermark = b.watermark
	}
	return b.cursorAt(sequence, watermark, key)
}
func (b *Broker) cursorAt(position, watermark uint64, key string) string {
	data := cursorData{Epoch: b.epoch, Sequence: format(watermark), Binding: key, IssuedAt: time.Now().Unix()}
	if b.options.ChangeLogWatermark {
		data.Position = format(position)
	}
	raw, _ := json.Marshal(data)
	mac := hmac.New(sha256.New, b.key)
	_, _ = mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (b *Broker) parseCursor(value, key string) (uint64, error) {
	bad := apicore.CursorExpired()
	if len(value) > 4096 {
		return 0, bad
	}
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return 0, bad
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return 0, bad
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, bad
	}
	mac := hmac.New(sha256.New, b.key)
	_, _ = mac.Write(raw)
	if base64.RawURLEncoding.EncodeToString(raw) != parts[0] || base64.RawURLEncoding.EncodeToString(signature) != parts[1] || !hmac.Equal(signature, mac.Sum(nil)) {
		return 0, bad
	}
	var c cursorData
	if json.Unmarshal(raw, &c) != nil || c.Epoch != b.epoch || c.Binding != key || time.Since(time.Unix(c.IssuedAt, 0)) > b.options.ReplayLifetime {
		return 0, bad
	}
	sequence := c.Sequence
	if b.options.ChangeLogWatermark {
		sequence = c.Position
	}
	n, err := decimal(sequence)
	if err != nil || n > b.sequence || n < b.replayFloor {
		return 0, bad
	}
	return n, nil
}

// The caller has already verified the signature and binding through parseCursor.
func cursorChangeSequence(value string) uint64 {
	raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(value, ".")[0])
	var c cursorData
	_ = json.Unmarshal(raw, &c)
	n, _ := decimal(c.Sequence)
	return n
}
