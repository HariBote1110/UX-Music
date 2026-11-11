package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
)

// A runner error whose Details is a typed nil pointer (as the syncrunner's peer failure
// conversion produced) must still end the job as failed with its original code.
func TestRunnerFailureWithTypedNilDetailsEndsFailed(t *testing.T) {
	s, _, p := fixture(t)
	j := accept(t, s, p, "metadataUpdateResult")
	var nilDetails *apitypes.ErrorDetails
	err := s.Start(j.JobId, runnerFunc(func(context.Context, JobHandle) error {
		return &apicore.APIError{Code: "invalid_request", Message: "invalid request", Details: nilDetails}
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, s, p, j.JobId, "failed")
	if got.Error == nil || got.Error.Code != "invalid_request" {
		t.Fatalf("want failed with invalid_request, got %+v", got.Error)
	}
}

// finishFailRepository rejects the first failures commits that persist a terminal failed job.
type finishFailRepository struct {
	repository.Repository
	mu       sync.Mutex
	failures int
	rejected int
}

func (r *finishFailRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	if len(q.Jobs) == 1 {
		var j apitypes.Job
		if json.Unmarshal(q.Jobs[0].Value, &j) == nil && j.Status == "failed" {
			r.mu.Lock()
			reject := r.rejected < r.failures
			if reject {
				r.rejected++
			}
			r.mu.Unlock()
			if reject {
				return repository.CommitResult{}, errors.New("simulated terminal write failure")
			}
		}
	}
	return r.Repository.Commit(ctx, q)
}

// When Finish fails twice, the job must still reach a terminal failed state so the slot is released.
func TestFinishFailingTwiceStillLeavesJobTerminal(t *testing.T) {
	r, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &finishFailRepository{Repository: r, failures: 2}
	s, err := New(wrapped, &notices{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); r.Close() })
	p := apicore.DevicePrincipal("dev_owner", apicore.ScopeSet{"library.write": {}})

	j := accept(t, s, p, "metadataUpdateResult")
	err = s.Start(j.JobId, runnerFunc(func(context.Context, JobHandle) error {
		return apicore.InvalidRequest()
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, s, p, j.JobId, "failed")
	if got.Error == nil || got.Error.Code != "internal_error" {
		t.Fatalf("want fallback failed with internal_error, got %+v", got.Error)
	}
	if wrapped.rejected != 2 {
		t.Fatalf("want two rejected terminal writes, got %d", wrapped.rejected)
	}
}
