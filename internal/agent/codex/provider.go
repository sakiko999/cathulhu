package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sakiko999/cathulhu/internal/agent"
	"github.com/sakiko999/cathulhu/internal/platform/proc"
)

const ProviderID = "codex"

// Provider implements agent.Provider using `codex app-server`.
type Provider struct {
	DefaultBinary string
	SpawnFunc     func(proc.Spec) (proc.ManagedProcess, error)
}

func NewProvider() *Provider {
	return &Provider{
		DefaultBinary: "codex",
		SpawnFunc:     proc.Spawn,
	}
}

func (p *Provider) ID() string { return ProviderID }

func (p *Provider) Capabilities() agent.Capabilities {
	return agent.Capabilities{
		SupportsInterrupt:  true,
		SupportsApproval:   true,
		SupportsResume:     true,
		SupportsEffort:     true,
		SupportsCompaction: true,
	}
}

func (p *Provider) resolveBinary(override string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	if strings.TrimSpace(p.DefaultBinary) != "" {
		return p.DefaultBinary
	}
	return "codex"
}

func (p *Provider) ListModels(ctx context.Context, binary string) ([]agent.ModelInfo, error) {
	mp, err := p.SpawnFunc(proc.Spec{
		Command: p.resolveBinary(binary),
		Args:    []string{"app-server"},
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = mp.KillTree() }()

	client := NewClient(mp.Stdin(), mp.Stdout(), mp.Stderr())
	defer func() { _ = client.Close() }()

	if err := client.Initialize(ctx, "cathulhu", "0.1.0"); err != nil {
		return nil, err
	}
	raw, err := client.Request(ctx, "model/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data []struct {
			Model                     string   `json:"model"`
			DisplayName               string   `json:"displayName"`
			SupportedReasoningEfforts []string `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	out := make([]agent.ModelInfo, 0, len(resp.Data))
	for _, m := range resp.Data {
		name := m.DisplayName
		if name == "" {
			name = m.Model
		}
		out = append(out, agent.ModelInfo{
			ID:      m.Model,
			Name:    name,
			Efforts: m.SupportedReasoningEfforts,
		})
	}
	return out, nil
}

func (p *Provider) StartSession(ctx context.Context, cfg agent.SessionConfig) (agent.SessionHandle, error) {
	mp, err := p.SpawnFunc(proc.Spec{
		Command: p.resolveBinary(cfg.Binary),
		Args:    []string{"app-server"},
		Dir:     cfg.WorkDir,
		Env:     cfg.ExtraEnv,
	})
	if err != nil {
		return nil, fmt.Errorf("spawn codex app-server: %w", err)
	}

	s := &codexSession{
		sessionID: cfg.SessionID,
		cfg:       cfg,
		proc:      mp,
		events:    make(chan agent.Event, 256),
		approvals: make(map[string]json.RawMessage),
	}
	s.coalescer = NewDeltaCoalescer(33*time.Millisecond, func(turnID, itemID, delta string) {
		s.emit(agent.Event{
			SessionID: s.sessionID,
			Kind:      agent.EventAssistantDelta,
			TurnID:    turnID,
			ItemID:    itemID,
			Text:      delta,
		})
	})

	s.client = NewClient(mp.Stdin(), mp.Stdout(), mp.Stderr())
	s.client.OnNotification = s.handleNotification
	s.client.OnServerRequest = s.handleServerRequest
	s.client.OnExit = func(exitErr error) {
		s.coalescer.Close()
		s.emit(agent.Event{
			SessionID: s.sessionID,
			Kind:      agent.EventProcessExited,
			Err:       exitErr,
		})
		s.closeEvents()
	}

	if err := s.client.Initialize(ctx, "cathulhu", "0.1.0"); err != nil {
		_ = s.Close()
		return nil, err
	}

	method := "thread/start"
	params := map[string]any{"cwd": cfg.WorkDir}
	if cfg.Model != "" {
		params["model"] = cfg.Model
	}
	if cfg.Effort != "" {
		params["reasoningEffort"] = cfg.Effort
	}
	if cfg.ProviderSessionID != "" {
		method = "thread/resume"
		params["threadId"] = cfg.ProviderSessionID
	}

	raw, err := s.client.Request(ctx, method, params)
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("codex %s: %w", method, err)
	}
	var threadResp struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(raw, &threadResp); err != nil {
		_ = s.Close()
		return nil, err
	}
	s.threadID = threadResp.Thread.ID
	s.emit(agent.Event{
		SessionID:         s.sessionID,
		Kind:              agent.EventThreadReady,
		ProviderSessionID: s.threadID,
	})
	return s, nil
}

type codexSession struct {
	sessionID string
	cfg       agent.SessionConfig
	proc      proc.ManagedProcess
	client    *Client
	coalescer *DeltaCoalescer

	threadID string

	eventsMu     sync.Mutex
	eventsClosed bool
	events       chan agent.Event

	approvalsMu sync.Mutex
	approvals   map[string]json.RawMessage
}

func (s *codexSession) ProviderSessionID() string { return s.threadID }

func (s *codexSession) Events() <-chan agent.Event { return s.events }

func (s *codexSession) SendTurn(ctx context.Context, text string) (string, error) {
	input := []map[string]any{
		{"type": "text", "text": text},
	}
	params := map[string]any{
		"threadId":            s.threadID,
		"input":               input,
		"clientUserMessageId": fmt.Sprintf("u-%d", time.Now().UnixNano()),
	}
	if s.cfg.Model != "" {
		params["model"] = s.cfg.Model
	}
	if s.cfg.Effort != "" {
		params["reasoningEffort"] = s.cfg.Effort
	}
	raw, err := s.client.Request(ctx, "turn/start", params)
	if err != nil {
		return "", err
	}
	var resp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(raw, &resp)
	return resp.Turn.ID, nil
}

func (s *codexSession) Interrupt(ctx context.Context) error {
	_, err := s.client.Request(ctx, "turn/interrupt", map[string]any{
		"threadId": s.threadID,
	})
	return err
}

func (s *codexSession) RespondApproval(_ context.Context, requestID string, decision string) error {
	s.approvalsMu.Lock()
	rawID, ok := s.approvals[requestID]
	if ok {
		delete(s.approvals, requestID)
	}
	s.approvalsMu.Unlock()
	if !ok {
		return fmt.Errorf("approval request %q not found", requestID)
	}
	return s.client.Reply(rawID, map[string]any{
		"decision": decision,
	})
}

func (s *codexSession) Close() error {
	s.coalescer.Close()
	_ = s.client.Close()
	err := s.proc.KillTree()
	s.closeEvents()
	return err
}

func (s *codexSession) emit(ev agent.Event) {
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	if s.eventsClosed {
		return
	}
	select {
	case s.events <- ev:
	default:
	}
}

func (s *codexSession) closeEvents() {
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	if !s.eventsClosed {
		s.eventsClosed = true
		close(s.events)
	}
}

func (s *codexSession) handleServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	reqKey := strings.Trim(string(id), `"`)
	s.approvalsMu.Lock()
	s.approvals[reqKey] = id
	s.approvalsMu.Unlock()

	var p struct {
		TurnID             string   `json:"turnId"`
		ItemID             string   `json:"itemId"`
		Command            string   `json:"command"`
		Reason             string   `json:"reason"`
		AvailableDecisions []string `json:"availableDecisions"`
	}
	_ = json.Unmarshal(params, &p)
	if len(p.AvailableDecisions) == 0 {
		p.AvailableDecisions = []string{"accept", "decline", "cancel"}
	}

	s.emit(agent.Event{
		SessionID: s.sessionID,
		Kind:      agent.EventApprovalReq,
		TurnID:    p.TurnID,
		ItemID:    p.ItemID,
		Approval: &agent.ApprovalRequest{
			RequestID:          reqKey,
			Method:             method,
			TurnID:             p.TurnID,
			ItemID:             p.ItemID,
			Command:            p.Command,
			Reason:             p.Reason,
			AvailableDecisions: p.AvailableDecisions,
		},
		Raw: params,
	})
}

func (s *codexSession) handleNotification(method string, params json.RawMessage) {
	switch method {
	case "item/agentMessage/delta":
		var p struct {
			TurnID string `json:"turnId"`
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.coalescer.Push(p.TurnID, p.ItemID, p.Delta)
		}

	case "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		var p struct {
			TurnID string `json:"turnId"`
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.emit(agent.Event{
				SessionID: s.sessionID,
				Kind:      agent.EventReasoningDelta,
				TurnID:    p.TurnID,
				ItemID:    p.ItemID,
				Text:      p.Delta,
			})
		}

	case "item/commandExecution/outputDelta", "item/fileChange/outputDelta":
		var p struct {
			TurnID string `json:"turnId"`
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.emit(agent.Event{
				SessionID: s.sessionID,
				Kind:      agent.EventToolOutput,
				TurnID:    p.TurnID,
				ItemID:    p.ItemID,
				Text:      p.Delta,
			})
		}

	case "item/completed":
		s.coalescer.Flush()
		var p struct {
			TurnID string `json:"turnId"`
			Item   struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) == nil && p.Item.Type == "agentMessage" {
			s.emit(agent.Event{
				SessionID: s.sessionID,
				Kind:      agent.EventAssistantDone,
				TurnID:    p.TurnID,
				ItemID:    p.Item.ID,
				Text:      p.Item.Text,
			})
		}

	case "turn/started":
		var p struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(params, &p)
		s.emit(agent.Event{
			SessionID: s.sessionID,
			Kind:      agent.EventTurnStarted,
			TurnID:    p.Turn.ID,
		})

	case "turn/completed":
		s.coalescer.Flush()
		var p struct {
			Turn struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(params, &p)
		s.emit(agent.Event{
			SessionID: s.sessionID,
			Kind:      agent.EventTurnCompleted,
			TurnID:    p.Turn.ID,
			Status:    p.Turn.Status,
		})

	case "thread/status/changed":
		var p struct {
			Status struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		if json.Unmarshal(params, &p) == nil && p.Status.Type != "" {
			s.emit(agent.Event{
				SessionID: s.sessionID,
				Kind:      agent.EventStatusChanged,
				Status:    p.Status.Type,
			})
		}

	case "error":
		s.emit(agent.Event{
			SessionID: s.sessionID,
			Kind:      agent.EventError,
			Text:      string(params),
			Raw:       params,
		})
	}
}
