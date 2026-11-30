package proc

import (
	"io"
)

// Spec describes a managed child process (e.g. codex app-server).
type Spec struct {
	Command string
	Args    []string
	Dir     string
	Env     []string
}

// ManagedProcess wraps an OS child process with guaranteed process-tree cleanup.
type ManagedProcess interface {
	PID() int
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Wait() error
	// KillTree terminates the process and all descendant processes cleanly.
	KillTree() error
}
