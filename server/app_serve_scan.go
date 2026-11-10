package server

import (
	"encoding/json"
	"fmt"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

// startHeadlessContractScan runs the contract scanLibrary job over every
// configured library root, the same job the Mac GUI runs through rescanLibrary.
// The job is started synchronously and awaited in the background, so start-up
// does not block on the scan. The legacy scanner is never used here: after
// migration the contract store is the source of truth.
func startHeadlessContractScan(r *APIRuntime) {
	var roots []apitypes.RootId
	libraryRoots, err := headlessInvoke(r, "getLibraryRoots", apitypes.GetLibraryRootsRequest{})
	if err != nil {
		fmt.Printf("[Serve] initial library scan failed: %v\n", err)
		return
	}
	for _, root := range libraryRoots.(apitypes.LibraryRoots).Roots {
		roots = append(roots, root.RootId)
	}
	if len(roots) == 0 {
		fmt.Println("[Serve] no library roots configured yet; skipping initial scan (run the GUI once to set one)")
		return
	}
	// The request key must be unique per launch: a receipt keyed by a fixed
	// string would hand a later launch the earlier job and skip the scan.
	launch := time.Now().UnixNano()
	scan := apitypes.ScanLibraryRequest{Body: apitypes.ScanRequest{RootIds: &roots}}
	started, err := headlessInvokeKeyed(r, "scanLibrary", fmt.Sprintf("headless-initial-scan-%d", launch), scan)
	if err != nil {
		fmt.Printf("[Serve] initial library scan failed: %v\n", err)
		return
	}
	job := started.(apitypes.Job)
	fmt.Printf("[Serve] initial library scan started (job %s, %d root(s))\n", job.JobId, len(roots))
	go awaitHeadlessScan(r, job.JobId)
}

// awaitHeadlessScan polls the job until it leaves its active states, then logs
// the outcome. It returns early when the runtime shuts down.
func awaitHeadlessScan(r *APIRuntime, id apitypes.JobId) {
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
		got, err := headlessInvokeKeyed(r, "getJob", fmt.Sprintf("headless-initial-scan-get-%s", id), apitypes.GetJobRequest{Path: apitypes.GetJobPath{Id: id}})
		if err != nil {
			fmt.Printf("[Serve] initial library scan status unavailable: %v\n", err)
			return
		}
		job := got.(apitypes.Job)
		switch job.Status {
		case apitypes.JobStatusQueued, apitypes.JobStatusRunning, apitypes.JobStatusCancelling, apitypes.JobStatusWaitingForOwner:
			continue
		case apitypes.JobStatusSucceeded, apitypes.JobStatusPartiallySucceeded:
			fmt.Printf("[Serve] initial library scan %s (job %s, %d item(s) processed)\n", job.Status, job.JobId, job.Progress.ItemsDone)
		default:
			fmt.Printf("[Serve] initial library scan %s (job %s)\n", job.Status, job.JobId)
		}
		return
	}
}

// headlessInvoke calls an operation through the runtime's in-process
// dispatcher with the local principal. It does not go through HTTP.
func headlessInvoke(r *APIRuntime, op string, input any) (any, error) {
	return headlessInvokeKeyed(r, op, "headless-"+op, input)
}

func headlessInvokeKeyed(r *APIRuntime, op, key string, input any) (any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	result, e := r.Dispatcher.Invoke(r.ctx, apicore.Request{OperationID: op, RequestID: key, Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: raw})
	if e != nil {
		return nil, fmt.Errorf("%s: %+v", op, e)
	}
	envelope, ok := result.Body.(apicore.ResponseEnvelope)
	if !ok {
		return nil, fmt.Errorf("%s: unexpected response body %T", op, result.Body)
	}
	return envelope.Result, nil
}
