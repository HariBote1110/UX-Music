// Package events provides transport-independent subscriptions and in-memory directive recovery.
package events

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

type Lane = apitypes.EventEnvelopeLane

const (
	Invalidation Lane = "invalidation"
	Progress     Lane = "progress"
	Directive    Lane = "directive"
)

// Envelope carries producer-only routing metadata alongside the contract DTO.
// Jobs require the original operation's scope and owner. ResourceID supplies
// the wire resourceId and the progress coalescing key within a topic and kind.
type Envelope struct {
	apitypes.EventEnvelope
	ResourceID    string
	RequiredScope string
	OwnerDeviceID string
	publishedAt   time.Time
	position      uint64
}

type Frame struct {
	Envelope *apitypes.EventEnvelope
	Error    *apicore.APIError
}

// Jobs use the producer-supplied operation scope rather than a fixed topic scope.
var topicScopes = map[string]string{
	"library": "library.read", "availability": "library.read",
	"queue": "playback.read", "playback": "playback.read", "outputs": "playback.read",
	"engine":        "receiver.report",
	"local.network": "local", "local.mtp": "local", "local.settings": "local",
}

var schemaOnce sync.Once
var schema *openapi3.Schema
var schemaError error
var featureScopes map[string]bool

func loadSchema() error {
	schemaOnce.Do(func() {
		doc, err := openapi3.NewLoader().LoadFromData(registry.Spec)
		if err != nil {
			schemaError = err
			return
		}
		if doc.Components == nil {
			schemaError = fmt.Errorf("contract has no components")
			return
		}
		envelope := doc.Components.Schemas["EventEnvelope"]
		scopes := doc.Components.Schemas["FeatureScope"]
		if envelope == nil || envelope.Value == nil || scopes == nil || scopes.Value == nil {
			schemaError = fmt.Errorf("contract is missing the EventEnvelope or FeatureScope schema")
			return
		}
		schema = envelope.Value
		featureScopes = map[string]bool{"local": true}
		for _, v := range scopes.Value.Enum {
			name, ok := v.(string)
			if !ok {
				schemaError = fmt.Errorf("contract FeatureScope contains a non-string value %v", v)
				return
			}
			featureScopes[name] = true
		}
	})
	return schemaError
}

func decimal(v string) (uint64, error) {
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil || strconv.FormatUint(n, 10) != v {
		return 0, fmt.Errorf("invalid decimal %q", v)
	}
	return n, nil
}

// copyEnvelope prevents mutation through generated union bytes and DTO pointers.
func copyEnvelope(e Envelope) Envelope {
	raw, _ := json.Marshal(e.EventEnvelope)
	var dto apitypes.EventEnvelope
	_ = json.Unmarshal(raw, &dto)
	e.EventEnvelope = dto
	return e
}

func validateEnvelope(e Envelope) error {
	// Do not rely on NewBroker having run first: the schema is a package
	// global and validation must never observe it unloaded.
	if err := loadSchema(); err != nil {
		return err
	}
	if e.Topic == nil || (*e.Topic != "jobs" && topicScopes[*e.Topic] == "") {
		return apicore.InvalidRequest()
	}
	if e.Kind != stringValue(e.Payload.Discriminator()) {
		return apicore.InvalidRequest()
	}
	expected := Invalidation
	if e.Kind == "jobs.progress" {
		expected = Progress
	}
	if e.Kind == "engine.directive" {
		expected = Directive
	}
	if e.Lane != expected || !strings.HasPrefix(e.Kind, *e.Topic+".") {
		return apicore.InvalidRequest()
	}
	if e.ResourceId == "" {
		return apicore.InvalidRequest()
	}
	if *e.Topic == "jobs" && (e.RequiredScope == "" || !featureScopes[e.RequiredScope] || e.OwnerDeviceID == "") {
		return apicore.InvalidRequest()
	}
	raw, err := json.Marshal(e.EventEnvelope)
	if err != nil {
		return err
	}
	var value any
	if err = json.Unmarshal(raw, &value); err != nil {
		return err
	}
	if err = schema.VisitJSON(value); err != nil {
		return fmt.Errorf("event schema: %w", err)
	}
	if _, err = decimal(e.Sequence); err != nil {
		return apicore.InvalidRequest()
	}
	if e.Revision != nil {
		if _, err = decimal(*e.Revision); err != nil {
			return apicore.InvalidRequest()
		}
	}
	// The schema's decimal pattern alone does not enforce the uint64 maximum.
	return validateDecimals(value)
}
func stringValue(v string, err error) string {
	if err != nil {
		return ""
	}
	return v
}
func validateDecimals(v any) error {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			if k == "revision" || k == "sequence" || strings.HasSuffix(k, "Revision") || strings.HasSuffix(k, "Sequence") || strings.HasSuffix(k, "Epoch") || k == "supersedesThrough" || k == "bytesDone" || k == "bytesTotal" || k == "sectorsDone" || k == "sectorsTotal" {
				s, ok := v.(string)
				if !ok {
					return apicore.InvalidRequest()
				}
				if _, err := decimal(s); err != nil {
					return apicore.InvalidRequest()
				}
			}
			if err := validateDecimals(v); err != nil {
				return err
			}
		}
	case []any:
		for _, v := range x {
			if err := validateDecimals(v); err != nil {
				return err
			}
		}
	}
	return nil
}
