package scenarios

import "testing"

func TestStartupScanJobPicksScanLibraryJob(t *testing.T) {
	items := []map[string]any{
		{"jobId": "j-other", "operationId": "importFiles", "status": "running"},
		{"jobId": "j-old", "operationId": "scanLibrary", "status": "succeeded"},
		{"jobId": "j-new", "operationId": "scanLibrary", "status": "running"},
	}
	id, status, found := startupScanJob(items)
	if !found || id != "j-new" || status != "running" {
		t.Fatalf("startupScanJob = (%q, %q, %t); want (j-new, running, true): an active scan is preferred", id, status, found)
	}
}

func TestStartupScanJobReportsTerminalScan(t *testing.T) {
	items := []map[string]any{
		{"jobId": "j-only", "operationId": "scanLibrary", "status": "succeeded"},
	}
	id, status, found := startupScanJob(items)
	if !found || id != "j-only" || status != "succeeded" {
		t.Fatalf("startupScanJob = (%q, %q, %t); want (j-only, succeeded, true)", id, status, found)
	}
}

func TestStartupScanJobNotFound(t *testing.T) {
	items := []map[string]any{
		{"jobId": "j-other", "operationId": "importFiles", "status": "running"},
	}
	if _, _, found := startupScanJob(items); found {
		t.Fatal("startupScanJob found a job although no scanLibrary job is listed")
	}
	if _, _, found := startupScanJob(nil); found {
		t.Fatal("startupScanJob found a job in an empty listing")
	}
}

func TestScanJobTerminalStates(t *testing.T) {
	cases := map[string]bool{
		"queued":             false,
		"running":            false,
		"cancelling":         false,
		"succeeded":          true,
		"partiallySucceeded": true,
		"failed":             true,
		"cancelled":          true,
	}
	for status, want := range cases {
		if got := scanJobTerminal(status); got != want {
			t.Errorf("scanJobTerminal(%q) = %t, want %t", status, got, want)
		}
	}
}
