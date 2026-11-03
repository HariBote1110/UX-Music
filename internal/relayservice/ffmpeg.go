package relayservice

import (
	"context"
	"io"
	"os/exec"
	"strconv"
	"sync"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
)

// FFmpegEncoder resolves the executable through the composition layer.
// PCMSource must supply interleaved IEEE float32 samples in little-endian order.
type FFmpegEncoder struct{ Path func() (string, error) }

func (e FFmpegEncoder) Open(parent context.Context, pcm PCMSource) (apihttp.FrameReader, error) {
	if e.Path == nil {
		return nil, apicore.CapabilityUnavailable()
	}
	path, err := e.Path()
	if err != nil || path == "" {
		return nil, apicore.CapabilityUnavailable()
	}
	format := pcm.Format()
	if format.SampleRate <= 0 || format.Channels < 1 || format.Channels > 8 {
		return nil, apicore.MediaFormatUnavailable()
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, path, "-f", "f32le", "-ar", strconv.Itoa(format.SampleRate), "-ac", strconv.Itoa(format.Channels), "-probesize", "32", "-analyzeduration", "0", "-i", "pipe:0", "-c:a", "aac", "-b:a", "256k", "-flush_packets", "1", "-f", "adts", "pipe:1")
	cmd.Stdin = pcm
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, apicore.CapabilityUnavailable()
	}
	if err = cmd.Start(); err != nil {
		cancel()
		out.Close()
		return nil, apicore.CapabilityUnavailable()
	}
	return &ffmpegFrames{cmd: cmd, out: out, pcm: pcm, cancel: cancel}, nil
}

type ffmpegFrames struct {
	cmd    *exec.Cmd
	out    io.ReadCloser
	pcm    PCMSource
	cancel context.CancelFunc
	once   sync.Once
}

func (f *ffmpegFrames) Next(ctx context.Context) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stop := context.AfterFunc(ctx, func() { _ = f.out.Close() })
	defer stop()
	header := make([]byte, 7)
	if _, e := io.ReadFull(f.out, header); e != nil {
		return nil, apicore.CapabilityUnavailable()
	}
	n := int(header[3]&3)<<11 | int(header[4])<<3 | int(header[5]>>5)
	if n < 7 || header[0] != 0xff || header[1]&0xf6 != 0xf0 {
		return nil, apicore.MediaFormatUnavailable()
	}
	b := make([]byte, n)
	copy(b, header)
	if _, e := io.ReadFull(f.out, b[7:]); e != nil {
		return nil, apicore.CapabilityUnavailable()
	}
	if !validADTS(b) {
		return nil, apicore.MediaFormatUnavailable()
	}
	return b, nil
}
func (f *ffmpegFrames) Close() error {
	f.once.Do(func() { f.cancel(); f.pcm.Close(); f.out.Close(); _ = f.cmd.Wait() })
	return nil
}
