package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// Capabilities lets the UI and orchestration engine adapt dynamically without
// hardcoding `if provider == "codex"`.
type Capabilities struct {
	SupportsInterrupt  bool `json:"supports_interrupt"`
	SupportsApproval   bool `json:"supports_approval"`
	SupportsResume     bool `json:"supports_resume"`
	SupportsEffort     bool `json:"supports_effort"`
	SupportsCompaction bool `json:"supports_compaction"`
}

// ModelInfo describes a model advertised by a provider.
type ModelInfo struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts,omitempty"`
}

// SessionConfig contains everything a Provider needs to start or resume a session.
type SessionConfig struct {
	SessionID         string
	WorkspaceID       string
	Role              string // "coordinator" | "worker"
	Tier              string // "smart" | "flash"
	WorkDir           string
	Model             string
	Effort            string
	Binary            string
	ProviderSessionID string   // non-empty to resume an existing provider thread
	ExtraEnv          []string // includes CATHULHU_IPC_ADDR, CATHULHU_SESSION_ID, etc.
	SystemPreamble    string
}

type EventKind string

const (
	EventThreadReady    EventKind = "thread_ready"
	EventTurnStarted    EventKind = "turn_started"
	EventAssistantDelta EventKind = "assistant_delta"
	EventAssistantDone  EventKind = "assistant_done"
	EventReasoningDelta EventKind = "reasoning_delta"
	EventToolOutput     EventKind = "tool_output"
	EventApprovalReq    EventKind = "approval_request"
	EventTurnCompleted  EventKind = "turn_completed"
	EventStatusChanged  EventKind = "status_changed"
	EventError          EventKind = "error"
	EventProcessExited  EventKind = "process_exited"
)

type ApprovalRequest struct {
	RequestID          string   `json:"request_id"`
	Method             string   `json:"method"`
	TurnID             string   `json:"turn_id,omitempty"`
	ItemID             string   `json:"item_id,omitempty"`
	Command            string   `json:"command,omitempty"`
	Reason             string   `json:"reason,omitempty"`
	AvailableDecisions []string `json:"available_decisions,omitempty"`
}

// Event is the unified, provider-agnostic event stream emitted by any SessionHandle.
type Event struct {
	SessionID         string           `json:"session_id"`
	Kind              EventKind        `json:"kind"`
	TurnID            string           `json:"turn_id,omitempty"`
	ItemID            string           `json:"item_id,omitempty"`
	ProviderSessionID string           `json:"provider_session_id,omitempty"`
	Text              string           `json:"text,omitempty"`
	Status            string           `json:"status,omitempty"`
	Approval          *ApprovalRequest `json:"approval,omitempty"`
	Raw               json.RawMessage  `json:"raw,omitempty"`
	Err               error            `json:"-"`
}

// SessionHandle represents one live structured agent session.
type SessionHandle interface {
	ProviderSessionID() string
	SendTurn(ctx context.Context, text string) (turnID string, err error)
	Interrupt(ctx context.Context) error
	RespondApproval(ctx context.Context, requestID string, decision string) error
	Events() <-chan Event
	Close() error
}

// Provider is the single extension point to add Claude Code, ACP, Pi, etc. later.
type Provider interface {
	ID() string
	Capabilities() Capabilities
	ListModels(ctx context.Context, binary string) ([]ModelInfo, error)
	StartSession(ctx context.Context, cfg SessionConfig) (SessionHandle, error)
}

// Registry maps provider IDs ("codex", future "claude-code", "acp") to implementations.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.ID()] = p
}

func (r *Registry) Get(id string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	if !ok {
		return nil, fmt.Errorf("agent provider %q not registered", id)
	}
	return p, nil
}
