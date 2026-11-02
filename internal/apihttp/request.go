package apihttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/getkin/kin-openapi/openapi3"
	"ux-music-sidecar/internal/apicore"
)

func mappingError(name string) *apicore.APIError {
	e := apicore.InvalidRequest()
	e.Details = map[string]any{"kind": "validation", "fields": []any{map[string]any{"pointer": name, "message": "invalid parameter"}}}
	return e
}
func scalar(s string, schema *openapi3.Schema) (any, error) {
	switch {
	case schema.Type.Is("integer"):
		return strconv.ParseInt(s, 10, 64)
	case schema.Type.Is("number"):
		return strconv.ParseFloat(s, 64)
	case schema.Type.Is("boolean"):
		return strconv.ParseBool(s)
	default:
		return s, nil
	}
}
func (h *Router) input(w http.ResponseWriter, r *http.Request, op route) (json.RawMessage, *apicore.APIError) {
	input := map[string]any{}
	for _, ref := range op.parameters {
		p := ref.Value
		var values []string
		switch p.In {
		case "path":
			values = []string{r.PathValue(p.Name)}
		case "query":
			values = r.URL.Query()[p.Name]
		case "header":
			values = r.Header.Values(p.Name)
		}
		if len(values) == 0 {
			continue
		}
		var v any
		var e error
		if p.Schema.Value.Type.Is("array") {
			items := make([]any, 0, len(values))
			for _, s := range values {
				x, err := scalar(s, p.Schema.Value.Items.Value)
				if err != nil {
					return nil, mappingError(p.Name)
				}
				items = append(items, x)
			}
			v = items
		} else {
			v, e = scalar(values[0], p.Schema.Value)
		}
		if e != nil {
			return nil, mappingError(p.Name)
		}
		key := p.In
		if key == "header" {
			key = "headers"
		}
		group, _ := input[key].(map[string]any)
		if group == nil {
			group = map[string]any{}
			input[key] = group
		}
		group[p.Name] = v
	}
	if op.ID == "writeUpload" {
		if r.ContentLength < 0 {
			return nil, mappingError("Content-Length")
		}
		input["transfer"] = map[string]any{"offset": r.Header.Get("Upload-Offset"), "byteSize": strconv.FormatInt(r.ContentLength, 10)}
	} else {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, h.maxJSON))
		if e != nil {
			var size *http.MaxBytesError
			if errors.As(e, &size) {
				return nil, apicore.PayloadTooLarge()
			}
			return nil, apicore.InvalidRequest()
		}
		if op.jsonBody && len(raw) > 0 {
			if !json.Valid(raw) {
				return nil, mappingError("body")
			}
			input["body"] = json.RawMessage(raw)
		}
	}
	raw, e := json.Marshal(input)
	if e != nil {
		return nil, apicore.InternalError()
	}
	return raw, nil
}
