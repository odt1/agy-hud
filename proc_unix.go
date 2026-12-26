//go:build !windows

package main

import (
	"bytes"
	"context"
	"os/exec"
	"syscall"
	"time"
)

// runCmdBounded runs a child process in its own process group so timeouts kill
// the entire descendant tree cleanly without leaving orphaned grandchildren.
func runCmdBounded(timeout time.Duration, stdin []byte, extraEnv []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Environ(), extraEnv...)
	}

	out := &cappedBuffer{max: maxCmdStdoutBytes}
	cmd.Stdout = out
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		return out.Bytes(), err
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
		return nil, ctx.Err()
	}
}
