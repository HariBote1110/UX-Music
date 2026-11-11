// Package runner builds the product binary and runs it headlessly (--serve) against
// a throwaway data folder. It never touches the user's real data folder.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	// defaultStartTimeout covers the one-time migration of an un-migrated folder, which
	// runs before the IPC socket appears (about 46 s on a real library).
	defaultStartTimeout = 180 * time.Second
	startProgressEvery  = 10 * time.Second
	defaultStopGrace    = 10 * time.Second
	probeInterval       = 200 * time.Millisecond
	probeRequestTimeout = 2 * time.Second
)

// Build compiles the product root package into outBinary with a plain `go build`.
// The root package embeds the renderer dist, which the repository already contains,
// so no build tags are needed for the headless mode.
func Build(ctx context.Context, repoRoot, outBinary string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-o", outBinary, ".")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go build failed: %w\n%s", err, tail(string(out), 40))
	}
	return nil
}

// Config describes one run.
type Config struct {
	Binary       string
	DataDir      string
	LogPath      string
	StartTimeout time.Duration
	StopGrace    time.Duration
	// Isolated sets UXM_NETWORK_ISOLATED=1: no LAN listener, no mDNS, no outbound peers.
	Isolated bool
}

// LoopbackOnlyEnv makes a synthetic run's product bind its LAN listener to 127.0.0.1 and skip mDNS advertising.
const LoopbackOnlyEnv = "UXM_LAN_LOOPBACK_ONLY=1"

// childEnv is the product's environment: the data folder, plus isolation for a copy run or
// loopback-only LAN for a synthetic run.
func childEnv(cfg Config) []string {
	env := append(os.Environ(), "UXM_USER_DATA_PATH="+cfg.DataDir)
	if cfg.Isolated {
		return append(env, IsolatedEnv)
	}
	return append(env, LoopbackOnlyEnv)
}

// SocketPath is where the product's local IPC listens for a given data folder.
func SocketPath(dataDir string) string {
	return filepath.Join(dataDir, "ipc", "api.sock")
}

// Process is a running product child.
type Process struct {
	cfg     Config
	cmd     *exec.Cmd
	logFile *os.File
	done    chan struct{}
	waitErr error
	stopped bool
	// StartDuration is the time from launch until the IPC socket answered.
	StartDuration time.Duration
}

// StopResult records how the child ended.
type StopResult struct {
	Exited        bool
	ExitDesc      string
	Killed        bool
	SocketRemoved bool
}

// Start launches `<binary> --serve` with UXM_USER_DATA_PATH set to DataDir, tees
// stdout and stderr into LogPath, and waits until the IPC socket answers a request.
func Start(ctx context.Context, cfg Config) (*Process, error) {
	if cfg.StartTimeout <= 0 {
		cfg.StartTimeout = defaultStartTimeout
	}
	if cfg.StopGrace <= 0 {
		cfg.StopGrace = defaultStopGrace
	}
	logFile, err := os.Create(cfg.LogPath)
	if err != nil {
		return nil, fmt.Errorf("create process log: %w", err)
	}
	cmd := exec.Command(cfg.Binary, "--serve")
	cmd.Env = childEnv(cfg)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	launched := time.Now()
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start %s: %w", cfg.Binary, err)
	}
	p := &Process{cfg: cfg, cmd: cmd, logFile: logFile, done: make(chan struct{})}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	if err := p.waitForSocket(ctx); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.StartDuration = time.Since(launched)
	return p, nil
}

// ErrExited is returned by WaitSocket when the process ends before its socket answers.
var ErrExited = errors.New("product exited before the IPC socket answered")

func (p *Process) waitForSocket(ctx context.Context) error {
	err := WaitSocket(ctx, p.cfg.DataDir, p.cfg.StartTimeout, p.Exited)
	if errors.Is(err, ErrExited) {
		return fmt.Errorf("%w: %s", ErrExited, p.exitDesc())
	}
	return err
}

// WaitSocket polls the IPC socket of dataDir until it answers a request, the timeout
// passes, or exited reports that the product has ended (then ErrExited).
func WaitSocket(ctx context.Context, dataDir string, timeout time.Duration, exited func() bool) error {
	sock := SocketPath(dataDir)
	client := &http.Client{
		Timeout: probeRequestTimeout,
		Transport: &http.Transport{DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			}},
	}
	if timeout <= 0 {
		timeout = defaultStartTimeout
	}
	begun := time.Now()
	deadline := begun.Add(timeout)
	nextProgress := begun.Add(startProgressEvery)
	var lastErr error
	for {
		if now := time.Now(); now.After(nextProgress) {
			fmt.Printf("waiting for the product to start: %s elapsed (timeout %s)\n", now.Sub(begun).Round(time.Second), timeout)
			nextProgress = now.Add(startProgressEvery)
		}
		if exited != nil && exited() {
			return ErrExited
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://uxm.local/v1/tracks?limit=1", nil)
		req.Header.Set("X-Request-Id", "e2everify-probe")
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("IPC socket did not answer within %s: %v", timeout, lastErr)
		}
		time.Sleep(probeInterval)
	}
}

// PID is the child process id.
func (p *Process) PID() int { return p.cmd.Process.Pid }

// Exited reports whether the child has ended.
func (p *Process) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Stop sends SIGTERM, waits StopGrace, then SIGKILL. It then checks that the
// child has exited and whether the IPC socket file was removed.
func (p *Process) Stop() StopResult {
	res := StopResult{}
	if !p.stopped {
		p.stopped = true
		if !p.Exited() {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-p.done:
			case <-time.After(p.cfg.StopGrace):
				res.Killed = true
				_ = p.cmd.Process.Kill()
				<-p.done
			}
		}
	}
	<-p.done
	res.Exited = true
	res.ExitDesc = p.exitDesc()
	_, err := os.Stat(SocketPath(p.cfg.DataDir))
	res.SocketRemoved = errors.Is(err, os.ErrNotExist)
	return res
}

// SocketPath is the IPC socket file of this child's data folder.
func (p *Process) SocketPath() string { return SocketPath(p.cfg.DataDir) }

// ExitedCleanly reports whether the child has ended with exit status 0.
func (p *Process) ExitedCleanly() bool {
	return p.Exited() && p.cmd.ProcessState != nil && p.cmd.ProcessState.Success()
}

// Close stops the child if it is still running and releases the log file. Safe to call repeatedly.
func (p *Process) Close() error {
	if p.logFile == nil {
		return nil
	}
	p.Stop()
	err := p.logFile.Close()
	p.logFile = nil
	return err
}

func (p *Process) exitDesc() string {
	if p.cmd.ProcessState == nil {
		if p.waitErr != nil {
			return p.waitErr.Error()
		}
		return "unknown"
	}
	return p.cmd.ProcessState.String()
}

func tail(s string, lines int) string {
	parts := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n")
}
