package server

import (
	"context"
	"path/filepath"
	"sync"
	"syscall"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

// The repository port carries a shared runtime dependency to the existing
// composition factories without a process-global registry or second cache.
type transcodeRepository struct {
	repository.Repository
	transcoder *transcode.Service
}

func (r *transcodeRepository) Transcoder() *transcode.Service { return r.transcoder }
func (r *APIRuntime) wireTranscode(root string, o APIRuntimeOptions, notifier *transcodeNotifications) repository.Repository {
	free := o.Phase3.FreeSpace
	if free == nil {
		free = func(ctx context.Context) (int64, error) {
			if e := ctx.Err(); e != nil {
				return 0, e
			}
			var st syscall.Statfs_t
			e := syscall.Statfs(root, &st)
			return int64(st.Bavail) * int64(st.Bsize), e
		}
	}
	shared := transcode.New(transcode.Options{Clock: o.Clock, Repository: r.repo, Jobs: r.Jobs, Blobs: uploadservice.NewFileBlobStore(filepath.Join(root, "blobs")), CacheDir: filepath.Join(root, "cache", "transcode"), Encode: o.TranscodeEncode, FFmpegPath: o.TranscodeFFmpegPath, Notify: notifier, FreeSpace: free})
	notifier.shared = shared
	r.transcoder = shared
	return &transcodeRepository{Repository: r.repo, transcoder: shared}
}
func (r *APIRuntime) closeTranscode() {
	if r.transcoder != nil {
		r.transcoder.Close()
	}
}

var _ interface{ Transcoder() *transcode.Service } = (*transcodeRepository)(nil)

// Shared conversion jobs retain Jobs' owner rules for every other operation.
type transcodeJobs struct {
	runtimeJobs
	shared *transcode.Service
}

func (s transcodeJobs) caller(c application.Caller, id string) application.Caller {
	if s.shared.Allows(c.Principal, id) {
		c.Principal = apicore.LocalPrincipal()
	}
	return c
}
func (s transcodeJobs) GetJob(ctx context.Context, c application.Caller, q api.GetJobRequest) (api.Job, error) {
	return s.runtimeJobs.GetJob(ctx, s.caller(c, q.Path.Id), q)
}
func (s transcodeJobs) CancelJob(ctx context.Context, c application.Caller, q api.CancelJobRequest) (api.Job, error) {
	return s.runtimeJobs.CancelJob(ctx, s.caller(c, q.Path.Id), q)
}
func (s transcodeJobs) ListJobItems(ctx context.Context, c application.Caller, q api.ListJobItemsRequest) (api.JobItemPage, error) {
	return s.runtimeJobs.ListJobItems(ctx, s.caller(c, q.Path.Id), q)
}

// Completion and progress reach all devices which joined the conversion.
type transcodeNotifications struct {
	mu     sync.Mutex
	base   *jobNotifier
	shared *transcode.Service
	peers  map[string]*jobNotifier
}

func (n *transcodeNotifications) Notify(v jobs.Notification) {
	n.base.Notify(v)
	if n.shared == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, owner := range n.shared.Owners(v.Job.JobId) {
		if owner == v.Job.OwnerDeviceId {
			continue
		}
		peer := n.peers[owner]
		if peer == nil {
			peer = &jobNotifier{broker: n.base.broker, repo: n.base.repo, clock: n.base.clock, revisions: map[string]uint64{}}
			n.peers[owner] = peer
		}
		copy := v
		copy.Job.OwnerDeviceId = owner
		peer.Notify(copy)
	}
}
