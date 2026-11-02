package spike

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"uxm-api-spike/gen"
)

func TestStrictHTTP(t *testing.T) {
	var page gen.TrackPage
	var failure gen.CallResponse
	for _, f := range fixtures(t) {
		if f.File == "valid/TrackPage.page.json" {
			if e := json.Unmarshal(rawFixture(t, f), &page); e != nil {
				t.Fatal(e)
			}
		}
		if f.File == "valid/CallResponse.failure.json" {
			if e := json.Unmarshal(rawFixture(t, f), &failure); e != nil {
				t.Fatal(e)
			}
		}
	}
	base, e := failure.AsFailureResponse()
	if e != nil {
		t.Fatal(e)
	}
	var data struct {
		Media string
		Cases []struct {
			Name, Method, Path, Header, Value, Body                  string
			Status                                                   int
			Code                                                     gen.ErrorCode
			MediaBody, ContentRange, ContentType, AcceptRanges, Etag string
		}
	}
	b, e := os.ReadFile("testdata/http.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &data); e != nil {
		t.Fatal(e)
	}
	h := gen.Handler(gen.NewStrictHandler(&spikeServer{page: page, failure: base, media: data.Media}, nil))
	for _, tc := range data.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			r := httptest.NewRequest(tc.Method, tc.Path, strings.NewReader(tc.Body))
			if tc.Header != "" {
				r.Header.Set(tc.Header, tc.Value)
			}
			if tc.Body != "" {
				r.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.Status {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if tc.Code != "" {
				var got gen.FailureResponse
				if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil {
					t.Fatal(e)
				}
				want := base
				want.Error.Code = tc.Code
				want.Error.Details = nil
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("failure mismatch: %+v", got)
				}
			}
			if tc.Name == "list" {
				want, _ := json.Marshal(page)
				if !reflect.DeepEqual(semantic(t, w.Body.Bytes()), semantic(t, want)) {
					t.Fatal("page mismatch")
				}
			}
			if tc.Name == "update" {
				want, _ := json.Marshal(page.Items[0])
				if !reflect.DeepEqual(semantic(t, w.Body.Bytes()), semantic(t, want)) {
					t.Fatal("track mismatch")
				}
			}
			if tc.MediaBody != "" {
				if w.Body.String() != tc.MediaBody {
					t.Fatal("media body mismatch")
				}
				for name, want := range map[string]string{"Content-Range": tc.ContentRange, "Content-Type": tc.ContentType, "Accept-Ranges": tc.AcceptRanges, "ETag": tc.Etag} {
					if w.Header().Get(name) != want {
						t.Fatalf("%s mismatch", name)
					}
				}
			}
		})
	}
}
func TestUnsupportedStrictServerDoesNotValidateRequiredFields(t *testing.T) {
	h := gen.Handler(gen.NewStrictHandler(&spikeServer{}, nil))
	for _, f := range fixtures(t) {
		if f.File != "invalid/CallRequest.missing-required.json" {
			continue
		}
		r := httptest.NewRequest("POST", "/v1/calls", strings.NewReader(string(rawFixture(t, f))))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("strict decoder behaviour changed: %d", w.Code)
		}
	}
}
