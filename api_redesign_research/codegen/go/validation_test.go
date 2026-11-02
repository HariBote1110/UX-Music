package spike

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
)

// Route each shared DTO through the same OpenAPI request-body validator used by
// HTTP middleware. DTOs without real request paths use a synthetic route only here.
func TestOpenAPIRequestValidationMiddleware(t *testing.T) {
	doc, e := openapi3.NewLoader().LoadFromFile("../openapi.yaml")
	if e != nil {
		t.Fatal(e)
	}
	for _, f := range fixtures(t) {
		t.Run(f.File, func(t *testing.T) {
			schema := doc.Components.Schemas[f.Schema]
			route := &routers.Route{Spec: doc, PathItem: &openapi3.PathItem{}, Operation: &openapi3.Operation{RequestBody: &openapi3.RequestBodyRef{Value: &openapi3.RequestBody{Required: true, Content: openapi3.Content{"application/json": &openapi3.MediaType{Schema: schema}}}}}}
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := openapi3filter.ValidateRequest(context.Background(), &openapi3filter.RequestValidationInput{Request: r, Route: route}); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodPost, "/fixture", bytes.NewReader(rawFixture(t, f)))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			want := http.StatusNoContent
			if f.Expectation != "accept" {
				want = http.StatusBadRequest
			}
			if w.Code != want {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
		})
	}
}
