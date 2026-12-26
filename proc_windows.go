//go:build windows

package main

import (
	"bytes"
	"context"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

const (
	createNoWindow               = 0x08000000
	jobObjectExtendedLimitInfo   = 9
	jobObjectLimitKillOnJobClose = 0x00002000
	processSetQuota              = 0x0100
	processTerminate             = 0x0001
)

var (
	modKernel32              = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW     = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObj = modKernel32.NewProc("SetInformationJobObject")
	procAssignProcToJobObj   = modKernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject   = modKernel32.NewProc("TerminateJobObject")
)

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectBasicLimitInfo struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobObjectExtendedLimitInfoStruct struct {
	BasicLimitInformation jobObjectBasicLimitInfo
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func createKillOnCloseJob() syscall.Handle {
	h, _, _ := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return 0
	}
	var info jobObjectExtendedLimitInfoStruct
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r, _, _ := procSetInformationJobObj.Call(
		h,
		jobObjectExtendedLimitInfo,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r == 0 {
		_ = syscall.CloseHandle(syscall.Handle(h))
		return 0
	}
	return syscall.Handle(h)
}

// runCmdBounded runs a child process with CREATE_NO_WINDOW and a Windows Job Object
// (KILL_ON_JOB_CLOSE) so timeouts or parent termination never leave orphaned grandchildren.
func runCmdBounded(timeout time.Duration, stdin []byte, extraEnv []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Environ(), extraEnv...)
	}

	out := &cappedBuffer{max: maxCmdStdoutBytes}
	cmd.Stdout = out
	cmd.Stderr = nil

	job := createKillOnCloseJob()
	if job != 0 {
		defer func() {
			_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
			_ = syscall.CloseHandle(job)
		}()
	}

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	if job != 0 && cmd.Process != nil {
		if ph, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid)); err == nil {
			_, _, _ = procAssignProcToJobObj.Call(uintptr(job), uintptr(ph))
			_ = syscall.CloseHandle(ph)
		}
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		return out.Bytes(), err
	case <-ctx.Done():
		if job != 0 {
			_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		} else if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
		return nil, ctx.Err()
	}
}
