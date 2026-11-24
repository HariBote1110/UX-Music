package platformservice

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/nativebridge"
)

type GoRuntimeStats struct{}

func (GoRuntimeStats) Sample(ctx context.Context) (RuntimeSample, error) {
	if e := ctx.Err(); e != nil {
		return RuntimeSample{}, e
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return RuntimeSample{GoHeapAllocBytes: stats.HeapAlloc, GoSysBytes: stats.Sys, GoroutineCount: runtime.NumGoroutine()}, nil
}

// ExecDependencyProbe reports PATH discovery separately from version probe failure.
type ExecDependencyProbe struct{}

func (ExecDependencyProbe) Probe(ctx context.Context, name string) (DependencyInfo, error) {
	path, e := exec.LookPath(name)
	if e != nil {
		problem := api.DependencyProblem("probeFailed")
		switch {
		case errors.Is(e, os.ErrPermission):
			problem = "notExecutable"
		case errors.Is(e, exec.ErrNotFound), errors.Is(e, os.ErrNotExist):
			problem = "notFound"
			for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
				if info, err := os.Stat(filepath.Join(dir, name)); err == nil && (info.IsDir() || info.Mode().Perm()&0111 == 0) {
					problem = "notExecutable"
					break
				}
			}
		}
		return DependencyInfo{Problem: problem}, e
	}
	info := DependencyInfo{Available: true, Path: path}
	args := []string{"--version"}
	switch name {
	case "ffmpeg", "ffprobe":
		args = []string{"-version"}
	case "cdparanoia", "cd-paranoia", "dns-sd":
		args = []string{"-V"}
	case "drutil", "launchctl":
		args = []string{"version"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, e := exec.CommandContext(probeCtx, path, args...).CombinedOutput()
	if e != nil {
		info.Problem = "probeFailed"
		if errors.Is(e, os.ErrPermission) {
			info.Problem = "notExecutable"
		}
		return info, e
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	info.Version = line
	return info, nil
}

// NativeDialogs maps the contract's string filters to nativebridge's private options.
type NativeDialogs struct{ Broker *nativebridge.DialogBroker }

func (n NativeDialogs) Select(ctx context.Context, r api.FileSelectionRequest) ([]string, error) {
	if n.Broker == nil {
		return nil, apicore.CapabilityUnavailable()
	}
	kind := "openFile"
	switch r.Kind {
	case "files":
		kind = "openMultipleFiles"
	case "folder":
		kind = "openDirectory"
	}
	type filter struct {
		DisplayName string
		Pattern     string
	}
	// A request without filters must stay filterless: an empty (non-nil)
	// list would read as an allow-list that allows nothing.
	var opts struct{ Filters []filter }
	if r.Filters != nil {
		opts.Filters = []filter{}
		for _, pattern := range *r.Filters {
			opts.Filters = append(opts.Filters, filter{pattern, pattern})
		}
	}
	paths, e := n.Broker.Request(ctx, kind, opts)
	if errors.Is(e, nativebridge.ErrNoDialogHandler) {
		return nil, apicore.CapabilityUnavailable()
	}
	return paths, e
}
