package proctree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	createJobObject          = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	terminateJobObject       = kernel32.NewProc("TerminateJobObject")
	resumeProcess            = syscall.NewLazyDLL("ntdll.dll").NewProc("NtResumeProcess")
)

// run runs cmd in a job object, which also holds the processes that cmd
// starts, and ends the whole job when the context of cmd ends. Windows ends
// it too when the job handle closes: when run returns, also after cmd ended
// by itself, and when this process exits for any other reason. No process
// gets a delay, so there is nothing for the kill channel to cut short.
func run(cmd *exec.Cmd, _ <-chan struct{}) error {
	job, err := newJob()
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(job)
	cmd.Cancel = func() error {
		terminateJobObject.Call(uintptr(job), 1)
		// The context can end before the process joins the job. The kill
		// fails when the process has ended, by itself or with the job.
		if cmd.Process.Kill() != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	// Go 1.26 closes the primary thread handle and cannot set the job
	// at creation. Suspend the command until it joins, then resume by
	// process handle. Go 1.28 adds SysProcAttr.Jobs for this.
	if err := resumeProcess.Find(); err != nil {
		return err
	}
	const createSuspended = 0x4
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.CreationFlags |= createSuspended
	cmd.SysProcAttr = &attr
	if err := cmd.Start(); err != nil {
		return err
	}
	var joined error
	err = cmd.Process.WithHandle(func(process uintptr) {
		if ok, _, err := assignProcessToJobObject.Call(uintptr(job), process); ok == 0 {
			joined = err
			return
		}
		if status, _, _ := resumeProcess.Call(process); int32(status) < 0 {
			joined = fmt.Errorf("NtResumeProcess: status %#x", uint32(status))
		}
	})
	if err = errors.Join(err, joined); err != nil {
		// The command is still suspended unless cancellation killed it.
		cmd.Process.Kill()
		cmd.Wait()
		return err
	}
	return cmd.Wait()
}

// newJob creates a job object that ends its processes when its last handle
// closes.
func newJob() (syscall.Handle, error) {
	job, _, err := createJobObject.Call(0, 0)
	if job == 0 {
		return 0, err
	}
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION has 144 bytes, or 112 with
	// 32-bit pointers. Its LimitFlags are at offset 16.
	const (
		extendedLimitInformation = 9
		killOnJobClose           = 0x2000
		size                     = 80 + 8*unsafe.Sizeof(uintptr(0))
	)
	limits := [18]uint64{2: killOnJobClose}
	if ok, _, err := setInformationJobObject.Call(job, extendedLimitInformation, uintptr(unsafe.Pointer(&limits)), size); ok == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return 0, err
	}
	return syscall.Handle(job), nil
}
