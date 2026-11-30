package orchestration_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sakiko999/cathulhu/internal/agent"
	"github.com/sakiko999/cathulhu/internal/orchestration"
	"github.com/sakiko999/cathulhu/internal/runtime"
)

// mockProvider records every delivered turn per session so we can assert
// exact event-driven wakeups without spawning a real LLM CLI.
type mockProvider struct {
	mu    sync.Mutex
	turns map[string][]string
}

func (m *mockProvider) ID() string                     { return "codex" }
func (m *mockProvider) Capabilities() agent.Capabilities { return agent.Capabilities{SupportsInterrupt: true} }
func (m *mockProvider) ListModels(context.Context, string) ([]agent.ModelInfo, error) {
	return nil, nil
}

func (m *mockProvider) StartSession(_ context.Context, cfg agent.SessionConfig) (agent.SessionHandle, error) {
	return &mockSession{
		id:     cfg.SessionID,
		parent: m,
		events: make(chan agent.Event, 32),
	}, nil
}

func (m *mockProvider) turnsFor(sessionID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.turns[sessionID]))
	copy(out, m.turns[sessionID])
	return out
}

type mockSession struct {
	id     string
	parent *mockProvider
	events chan agent.Event
}

func (s *mockSession) ProviderSessionID() string { return "mock-" + s.id }
func (s *mockSession) Events() <-chan agent.Event { return s.events }
func (s *mockSession) Interrupt(context.Context) error { return nil }
func (s *mockSession) RespondApproval(context.Context, string, string) error { return nil }
func (s *mockSession) Close() error { close(s.events); return nil }

func (s *mockSession) SendTurn(_ context.Context, text string) (string, error) {
	s.parent.mu.Lock()
	if s.parent.turns == nil {
		s.parent.turns = make(map[string][]string)
	}
	s.parent.turns[s.id] = append(s.parent.turns[s.id], text)
	s.parent.mu.Unlock()

	// Immediately complete the turn so queued deliveries flush deterministically.
	s.events <- agent.Event{SessionID: s.id, Kind: agent.EventTurnStarted, TurnID: "t1"}
	s.events <- agent.Event{SessionID: s.id, Kind: agent.EventAssistantDone, TurnID: "t1", Text: "ack"}
	s.events <- agent.Event{SessionID: s.id, Kind: agent.EventTurnCompleted, TurnID: "t1", Status: "completed"}
	return "t1", nil
}

func TestSingleWorkspaceMultiAgentWorkflowLoop(t *testing.T) {
	tmp := t.TempDir()
	mp := &mockProvider{}
	rt, err := runtime.New(runtime.Options{
		DataDir:   filepath.Join(tmp, "data"),
		IPCAddr:   filepath.Join(tmp, "cathulhu.sock"),
		Providers: []agent.Provider{mp},
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close(context.Background())

	ctx := context.Background()
	ws, err := rt.AddWorkspace(ctx, filepath.Join(tmp, "repo"))
	if err != nil {
		t.Fatalf("AddWorkspace: %v", err)
	}
	coord, err := rt.CreateCoordinatorSession(ctx, ws.ID, "smart", "Main")
	if err != nil {
		t.Fatalf("CreateCoordinatorSession: %v", err)
	}

	// 1. Coordinator spawns a flash helper agent.
	spawned, err := rt.Engine().SpawnWorker(ctx, coord.ID, orchestration.SpawnRequest{
		Tier:     "flash",
		Worktree: "shared",
		Spec:     "Write unit tests for auth",
	})
	if err != nil {
		t.Fatalf("SpawnWorker: %v", err)
	}

	// 2. Non-coordinator must NOT be allowed to spawn nested workers.
	if _, err := rt.Engine().SpawnWorker(ctx, spawned.WorkerSessionID, orchestration.SpawnRequest{
		Tier: "flash",
		Spec: "illegal nested spawn",
	}); err == nil {
		t.Fatalf("expected worker SpawnWorker to be rejected")
	}

	// 3. Status mail must NEVER wake the coordinator.
	if _, err := rt.Engine().Send(ctx, spawned.WorkerSessionID, coord.ID, "status", "halfway there", "op-st-1"); err != nil {
		t.Fatalf("Send status: %v", err)
	}
	if len(mp.turnsFor(coord.ID)) != 0 {
		t.Fatalf("status mail must not wake coordinator, got turns=%v", mp.turnsFor(coord.ID))
	}

	// 4. Worker asks coordinator -> wakes coordinator.
	qMail, err := rt.Engine().Ask(ctx, spawned.WorkerSessionID, "Use table-driven tests?", "op-ask-1")
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	coordTurns := mp.turnsFor(coord.ID)
	if len(coordTurns) != 1 || !strings.Contains(coordTurns[0], "Use table-driven tests?") {
		t.Fatalf("expected coordinator wakeup with question, got %v", coordTurns)
	}

	// 5. Coordinator replies -> wakes worker.
	if _, err := rt.Engine().Reply(ctx, coord.ID, qMail.ID, "Yes, table-driven.", "op-rep-1"); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	workerTurns := mp.turnsFor(spawned.WorkerSessionID)
	if len(workerTurns) < 2 || !strings.Contains(workerTurns[len(workerTurns)-1], "Yes, table-driven.") {
		t.Fatalf("expected worker wakeup with reply, got %v", workerTurns)
	}

	// 6. Worker reports done -> settles task and wakes coordinator.
	if _, err := rt.Engine().Done(ctx, spawned.WorkerSessionID, "succeeded", "Added 5 tests in auth_test.go", "op-done-1"); err != nil {
		t.Fatalf("Done: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	coordTurns = mp.turnsFor(coord.ID)
	if len(coordTurns) != 2 || !strings.Contains(coordTurns[1], "Added 5 tests in auth_test.go") {
		t.Fatalf("expected coordinator wakeup with worker done summary, got %v", coordTurns)
	}

	tk, err := rt.Store().GetTask(spawned.TaskID)
	if err != nil || tk.Status != "completed" {
		t.Fatalf("expected task completed, got %+v err=%v", tk, err)
	}
}
