package instancelock

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The helper holds a real kernel lock until its parent closes stdin or kills it.
func TestLockHelper(t *testing.T) {
	dir := os.Getenv("UXM_LOCK_TEST_DIR")
	if dir == "" {
		return
	}
	release, err := Acquire(dir, Holder{App: "native", Mode: "gui"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if content := os.Getenv("UXM_LOCK_TEST_CONTENT"); content != "" {
		if content == "empty" {
			content = ""
		}
		if err := os.WriteFile(filepath.Join(dir, ".instance.lock"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fmt.Println("ready")
	_, _ = bufio.NewReader(os.Stdin).ReadByte()
}

func holderProcess(t *testing.T, dir, content string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelper$")
	cmd.Env = append(os.Environ(), "UXM_LOCK_TEST_DIR="+dir, "UXM_LOCK_TEST_CONTENT="+content)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = input.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); ready <- line }()
	select {
	case line := <-ready:
		if line != "ready\n" {
			t.Fatalf("helper: %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("helper timed out")
	}
	return cmd
}

func TestConflictAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	cmd := holderProcess(t, dir, "")
	release, err := Acquire(dir, Holder{App: "wails", Mode: "serve"})
	if release != nil {
		release()
		t.Fatal("conflict returned release")
	}
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Holder == nil {
		t.Fatalf("conflict: %#v", err)
	}
	h := conflict.Holder
	if h.App != "native" || h.Mode != "gui" || h.PID != cmd.Process.Pid || h.StartedAt.IsZero() {
		t.Fatalf("holder: %+v", h)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".instance.lock"))
	if err != nil {
		t.Fatal(err)
	}
	var saved Holder
	if err := json.Unmarshal(data, &saved); err != nil || saved != *h {
		t.Fatalf("saved: %s, %v", data, err)
	}
}

func TestDifferentDirectoriesAndRelease(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	release, err := Acquire(dir, Holder{App: "wails", Mode: "gui"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other, err := Acquire(t.TempDir(), Holder{App: "native", Mode: "headless"})
	if err != nil {
		t.Fatal(err)
	}
	defer other()
	release()
	release()
	again, err := Acquire(dir, Holder{App: "native", Mode: "gui"})
	if err != nil {
		t.Fatal(err)
	}
	defer again()
}

func TestKilledHolderReleasesLock(t *testing.T) {
	dir := t.TempDir()
	cmd := holderProcess(t, dir, "")
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	release, err := Acquire(dir, Holder{App: "wails", Mode: "gui"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
}

func TestUnreadableHolderStillConflicts(t *testing.T) {
	for _, content := range []string{"empty", "{broken", "null", "{}"} {
		t.Run(content, func(t *testing.T) {
			dir := t.TempDir()
			holderProcess(t, dir, content)
			release, err := Acquire(dir, Holder{App: "wails", Mode: "gui"})
			if release != nil {
				release()
				t.Fatal("acquired held lock")
			}
			var conflict *ConflictError
			if !errors.As(err, &conflict) || conflict.Holder != nil {
				t.Fatalf("conflict: %#v", err)
			}
		})
	}
}

func TestAcquireFailureIsNotConflict(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Acquire(file, Holder{})
	var conflict *ConflictError
	if err == nil || errors.As(err, &conflict) {
		t.Fatalf("error: %v", err)
	}
}
