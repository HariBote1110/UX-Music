package apicore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

type operation struct {
	registry.Operation
	input, output *openapi3.Schema
	envelopes     map[string]*openapi3.Schema
	deadline      time.Duration
	anyScope      bool
}

type contract struct {
	operations map[string]operation
	statuses   map[string]*int
	features   []string
}

var contractOnce sync.Once
var cachedContract *contract
var contractError error

func extension(value any, target any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func loadContract() (*contract, error) {
	contractOnce.Do(func() { cachedContract, contractError = parseContract() })
	return cachedContract, contractError
}

func parseContract() (*contract, error) {
	return parseContractSpec(registry.Spec)
}

func parseContractSpec(data []byte) (*contract, error) {
	spec, err := openapi3.NewLoader().LoadFromData(data)
	if err != nil {
		return nil, err
	}
	if spec.Components == nil || spec.Paths == nil {
		return nil, errors.New("contract is missing components or paths")
	}
	errorCode := spec.Components.Schemas["ErrorCode"]
	featureScope := spec.Components.Schemas["FeatureScope"]
	if errorCode == nil || errorCode.Value == nil || featureScope == nil || featureScope.Value == nil {
		return nil, errors.New("contract is missing the ErrorCode or FeatureScope schema")
	}
	c := &contract{operations: map[string]operation{}}
	if err = extension(errorCode.Value.Extensions["x-http-status"], &c.statuses); err != nil {
		return nil, err
	}
	for _, scope := range featureScope.Value.Enum {
		name, ok := scope.(string)
		if !ok {
			return nil, fmt.Errorf("contract FeatureScope contains a non-string value %v", scope)
		}
		c.features = append(c.features, name)
	}
	for _, op := range registry.Operations {
		if op.ID == "" {
			return nil, errors.New("contract contains an operation with an empty ID")
		}
		path := spec.Paths.Value(op.Path)
		if path == nil {
			return nil, fmt.Errorf("missing path for %s", op.ID)
		}
		source := path.GetOperation(op.Method)
		if source == nil || source.OperationID != op.ID {
			return nil, fmt.Errorf("missing operation %s", op.ID)
		}
		input, output := spec.Components.Schemas[op.RequestSchema], spec.Components.Schemas[op.ResponseSchema]
		if input == nil || output == nil || input.Value == nil || output.Value == nil {
			return nil, fmt.Errorf("missing schema for %s", op.ID)
		}
		for _, schema := range []*openapi3.Schema{input.Value, output.Value} {
			if err = schema.Validate(context.Background()); err != nil {
				return nil, fmt.Errorf("%s: %w", op.ID, err)
			}
		}
		milliseconds := int64(5000)
		if value, ok := source.Extensions["x-deadline-milliseconds"]; ok && value != nil {
			if err = extension(value, &milliseconds); err != nil {
				return nil, err
			}
		}
		var mode string
		if value, ok := source.Extensions["x-scope-mode"]; ok {
			if err = extension(value, &mode); err != nil {
				return nil, err
			}
		}
		envelopes := map[string]*openapi3.Schema{}
		responseName := strings.ToUpper(op.ID[:1]) + op.ID[1:] + "Response"
		if source.Responses != nil {
			for status, response := range source.Responses.Map() {
				if len(status) != 3 || status[0] != '2' || response.Value == nil {
					continue
				}
				media := response.Value.Content.Get("application/json")
				if media != nil && media.Schema != nil && media.Schema.Value != nil && media.Schema.Ref == "#/components/schemas/"+responseName && media.Schema.Value.Properties["result"] != nil {
					envelopes[status] = media.Schema.Value
				}
			}
		}
		c.operations[op.ID] = operation{envelopes: envelopes, Operation: op, input: input.Value, output: output.Value, deadline: time.Duration(milliseconds) * time.Millisecond, anyScope: mode == "any"}
	}
	return c, nil
}

func decodeJSONInto(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func decodeJSON(raw []byte) (any, error) {
	var value any
	err := decodeJSONInto(raw, &value)
	return value, err
}

func validateInput(op operation, raw []byte) (any, *APIError) {
	value, err := decodeJSON(raw)
	if err == nil {
		err = op.input.VisitJSON(value)
	}
	if err == nil {
		return value, nil
	}
	pointer := ""
	var schemaError *openapi3.SchemaError
	if errors.As(err, &schemaError) {
		for _, part := range schemaError.JSONPointer() {
			pointer += "/" + strings.ReplaceAll(strings.ReplaceAll(part, "~", "~0"), "/", "~1")
		}
	}
	e := InvalidRequest()
	// Schema error strings can contain submitted values; return only a safe field diagnostic.
	e.Details = apitypes.ValidationErrorDetails{Kind: "validation", Fields: []apitypes.ValidationIssue{{Pointer: pointer, Message: "Value does not match the request schema"}}}
	return nil, e
}
