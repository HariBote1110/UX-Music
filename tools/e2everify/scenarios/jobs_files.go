package scenarios

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "60-jobs-files", Run: runJobsFilesScenario}) }

// finishedJob is one entry of listJobs whose status is final.
type finishedJob struct{ id, revision string }

// findFinishedJob returns the first listed job in a terminal state. Job list items carry jobId.
func findFinishedJob(ctx context.Context, s *Session) (finishedJob, bool) {
	res := s.Call(ctx, "listJobs", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	page := resultOf(res)
	items, _ := page["items"].([]any)
	for _, item := range items {
		obj, _ := item.(map[string]any)
		if jobTerminal(str(obj, "status")) {
			return finishedJob{id: str(obj, "jobId"), revision: str(obj, "revision")}, true
		}
	}
	return finishedJob{}, false
}

// runJobsFilesScenario covers job reads and cancel on a finished job, the headless grant
// attempt, and loudness analysis and normalisation on an extra track in a scenario temp folder.
func runJobsFilesScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	s.Call(ctx, "listJobs", invoke.Input{})
	if job, ok := findFinishedJob(ctx, s); ok {
		got := resultOf(s.Call(ctx, "getJob", invoke.Input{PathParams: map[string]string{"id": job.id}}))
		c.expect("jobs.get-finished", got != nil && jobTerminal(str(got, "status")),
			"getJob returns a finished job",
			"getJob of a listed finished job did not return a terminal status")
		s.Call(ctx, "listJobItems", invoke.Input{PathParams: map[string]string{"id": job.id}})
		// A finished job is rejected with 412. That is an error path, so it is probed without
		// recording. A successful cancel needs a job still running, which the fixture never leaves.
		rejected := s.Probe(ctx, "cancelJob", invoke.Input{
			PathParams: map[string]string{"id": job.id},
			Body:       map[string]any{"expectedRevision": job.revision},
		})
		c.expect("jobs.cancel-finished-rejected", rejected.Status == 412 && rejected.ErrorCode == "precondition_failed",
			"cancelJob on a finished job is rejected with 412 precondition_failed",
			fmt.Sprintf("cancelJob on a finished job: status %d code %q (%s)", rejected.Status, rejected.ErrorCode, rejected.Message))
		s.setNote("cancelJob", "only a finished job was available: the contract rejects it with 412 precondition_failed (probed, not recorded); a successful cancel needs a running job, which the sub-second fixture jobs never are")
	} else {
		c.expect("jobs.finished-job", false, "", "no finished job is listed to read or cancel")
	}

	grantDroppedFiles(ctx, s, &c)
	loudnessAndNormalisation(ctx, s, m, &c)
	return c.out
}

// grantDroppedFiles offers a real file the scenario created in a temp folder. The
// call is GUI-only, so it is expected to report unavailable on a headless host.
func grantDroppedFiles(ctx context.Context, s *Session, c *checks) {
	dir, err := os.MkdirTemp("", "e2everify-grant-")
	if err != nil {
		c.expect("grant.temp-folder", false, "", err.Error())
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "dropped.wav")
	if err := fixture.WriteTone(path, 1100); err != nil {
		c.expect("grant.write-file", false, "", err.Error())
		return
	}
	res := s.Call(ctx, "grantDroppedFiles", invoke.Input{Body: map[string]any{"paths": []string{path}}})
	if res.Outcome == invoke.OutcomePass {
		c.expect("grant.dropped-files", true, "grantDroppedFiles granted the temp file headlessly", "")
	}
	s.setNote("importLocalFiles", "needs grant ids from selectLocalFiles or grantDroppedFiles; both are GUI-only on this headless host, so no valid body can be built")
}

// loudnessAndNormalisation analyses an extra track, previews and applies normalisation on it,
// and reads the results back. The extra track is removed at the end.
func loudnessAndNormalisation(ctx context.Context, s *Session, m fixture.Manifest, c *checks) {
	extra, err := addExtraTrack(ctx, s, m, "analysis", 990)
	if err != nil {
		c.expect("analysis.add-extra", false, "", err.Error())
		return
	}
	pending := &extra
	defer func() {
		if pending != nil {
			_ = removeExtraTrack(context.Background(), s, *pending)
		}
	}()

	started := s.Call(ctx, "analyseLoudness", invoke.Input{Body: map[string]any{
		"trackIds": []string{extra.trackID},
		"metric":   "integratedLufs",
	}})
	if id, err := startJob(started, "analyseLoudness"); err != nil {
		c.expect("analysis.loudness", false, "", err.Error())
	} else if err := finishJob(ctx, s, id, "analyseLoudness"); err != nil {
		c.expect("analysis.loudness", false, "", err.Error())
	} else {
		page := resultOf(s.Call(ctx, "listLoudness", invoke.Input{}))
		items, _ := page["items"].([]any)
		found := false
		for _, item := range items {
			obj, _ := item.(map[string]any)
			if str(obj, "trackId") == extra.trackID {
				found = true
			}
		}
		c.expect("analysis.loudness-readback", found,
			"analyseLoudness stores a measurement for the extra track",
			"listLoudness has no measurement for the extra track")
	}

	normalisation := map[string]any{
		"trackIds":                  []string{extra.trackID},
		"backup":                    true,
		"outputMode":                "overwrite",
		"preserveRelativeHierarchy": false,
		"preventClipping":           true,
		"targetMetric":              "integratedLufs",
		"targetValue":               -18.0,
	}
	before, err := os.ReadFile(extra.path)
	if err != nil {
		c.expect("normalise.read-before", false, "", err.Error())
		return
	}
	previewOK := jobOK(ctx, s, "previewNormalisation", normalisation)
	afterPreview, _ := os.ReadFile(extra.path)
	c.expect("normalise.preview", previewOK && bytes.Equal(before, afterPreview),
		"previewNormalisation finished and left the extra file byte-identical",
		fmt.Sprintf("previewNormalisation ok=%v, file changed by preview=%v", previewOK, !bytes.Equal(before, afterPreview)))
	applyOK := jobOK(ctx, s, "normaliseAudio", normalisation)
	afterApply, _ := os.ReadFile(extra.path)
	c.expect("normalise.apply", applyOK && !bytes.Equal(before, afterApply),
		"normaliseAudio finished and rewrote the extra file (read back from disk)",
		fmt.Sprintf("normaliseAudio ok=%v, file changed=%v", applyOK, !bytes.Equal(before, afterApply)))

	if err := removeExtraTrack(ctx, s, extra); err != nil {
		c.expect("analysis.remove-extra", false, "", err.Error())
		return
	}
	pending = nil
}

// jobOK starts a job operation with body, waits for it, and reports whether it succeeded.
func jobOK(ctx context.Context, s *Session, opID string, body map[string]any) bool {
	id, err := startJob(s.Call(ctx, opID, invoke.Input{Body: body}), opID)
	if err != nil {
		return false
	}
	return finishJob(ctx, s, id, opID) == nil
}
