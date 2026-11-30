//go:build windows

package proc

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsManagedProcess struct {
	cmd    *exec.Cmd
	job    windows.Handle
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	killOnce sync.Once
	jobMu    sync.Mutex
}

// Spawn launches a child process inside a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so closing the job terminates the entire
// descendant process tree (preventing orphaned node/pwsh locks on worktrees).
func Spawn(spec Spec) (ManagedProcess, error) {
	command, args, err := resolveWindowsCommand(spec.Command, spec.Args)
	if err != nil {
		return nil, err
	}

	job, err := createKillOnCloseJob()
	if err != nil {
		return nil, fmt.Errorf("create windows job object: %w", err)
	}

	cmd := exec.Command(command, args...)
	cmd.Dir = spec.Dir
	if len(spec.Env) > 0 {
		cmd.Env = append(os.Environ(), spec.Env...)
	}
	cmd.SysProcAttr = &windows.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}

	// Immediately assign the child to our kill-on-close Job Object.
	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err == nil {
		assignErr := windows.AssignProcessToJobObject(job, procHandle)
		_ = windows.CloseHandle(procHandle)
		if assignErr != nil {
			// If an outer job forbids nesting, keep running with fallback KillTree.
			_ = windows.CloseHandle(job)
			job = 0
		}
	}

	return &windowsManagedProcess{
		cmd:    cmd,
		job:    job,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}, nil
}

func resolveWindowsCommand(command string, args []string) (string, []string, error) {
	resolved, err := exec.LookPath(command)
	if err != nil {
		return command, args, nil
	}
	ext := strings.ToLower(filepath.Ext(resolved))
	if ext == ".cmd" || ext == ".bat" {
		// Run batch shims cleanly via cmd.exe /d /s /c without popping a console window.
		cmdArgs := append([]string{"/d", "/s", "/c", resolved}, args...)
		return "cmd.exe", cmdArgs, nil
	}
	return resolved, args, nil
}

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func (p *windowsManagedProcess) PID() int {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *windowsManagedProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *windowsManagedProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *windowsManagedProcess) Stderr() io.ReadCloser { return p.stderr }

func (p *windowsManagedProcess) Wait() error {
	err := p.cmd.Wait()
	p.closeJob()
	return err
}

func (p *windowsManagedProcess) KillTree() error {
	var killErr error
	p.killOnce.Do(func() {
		p.jobMu.Lock()
		job := p.job
		p.job = 0
		p.jobMu.Unlock()

		if job != 0 {
			killErr = windows.TerminateJobObject(job, 1)
			_ = windows.CloseHandle(job)
			return
		}
		if p.cmd != nil && p.cmd.Process != nil {
			killErr = p.cmd.Process.Kill()
		}
	})
	return killErr
}

func (p *windowsManagedProcess) closeJob() {
	p.jobMu.Lock()
	job := p.job
	p.job = 0
	p.jobMu.Unlock()
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
}
