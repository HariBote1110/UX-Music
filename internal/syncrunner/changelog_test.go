package syncrunner

import (
	"bytes"
	"testing"

	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/storage"
)

func TestJobsChangeLog(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	a.jobs.Close()
	recorder := &recordingRepository{Repository: a.repo}
	service, err := jobs.New(recorder, nil)
	require(t, err)
	t.Cleanup(service.Close)
	a.jobs = service
	a.service.options.Repository = recorder
	a.service.options.Jobs = service
	targetRun(t, a, b.id, "pull", true, "jobs-log")
	service.Close()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	definitions, items := 0, 0
	for _, q := range recorder.commits {
		for _, entity := range q.Entities {
			if entity.Collection != storage.JobDefinitions && entity.Collection != storage.JobItems {
				continue
			}
			matches := 0
			for _, entry := range q.ChangeLog {
				if entry.Collection == entity.Collection && entry.ID == entity.ID && entry.Delete == entity.Delete && bytes.Equal(entry.Value, entity.Value) {
					matches++
				}
			}
			if matches != 1 {
				t.Fatalf("job entity has %d matching changelog entries", matches)
			}
			if entity.Collection == storage.JobDefinitions {
				definitions++
			} else {
				items++
			}
		}
	}
	if definitions == 0 || items == 0 {
		t.Fatal("fixture did not exercise jobs and items")
	}
}
