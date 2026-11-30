//go:build !windows

package proc

import (
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
)

type unixManagedProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	stderr   io.ReadCloser
	killOnce sync.Once
}

// Spawn launches a child process in its own POSIX process group so KillTree
// cleanly reaps all descendants.
func Spawn(spec Spec) (ManagedProcess, error) {
	cmd := exec.Command(spec.Command, spec.Args...)
	cmd.Dir = spec.Dir
	if len(spec.Env) > 0 {
		cmd.Env = append(os.Environ(), spec.Env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &unixManagedProcess{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}, nil
}

func (p *unixManagedProcess) PID() int {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *unixManagedProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *unixManagedProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *unixManagedProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *unixManagedProcess) Wait() error           { return p.cmd.Wait() }

func (p *unixManagedProcess) KillTree() error {
	var err error
	p.killOnce.Do(func() {
		if p.cmd != nil && p.cmd.Process != nil {
			err = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		}
	})
	return err
}
