package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sakiko999/cathulhu/internal/agent"
	"github.com/sakiko999/cathulhu/internal/platform/proc"
)

type fakeManagedProc struct {
	stdinW  *io.PipeWriter
	stdoutR *io.PipeReader
	stderrR *io.PipeReader
	done    chan struct{}
}

func (f *fakeManagedProc) PID() int              { return 9999 }
func (f *fakeManagedProc) Stdin() io.WriteCloser { return f.stdinW }
func (f *fakeManagedProc) Stdout() io.ReadCloser { return f.stdoutR }
func (f *fakeManagedProc) Stderr() io.ReadCloser { return f.stderrR }
func (f *fakeManagedProc) Wait() error           { <-f.done; return nil }
func (f *fakeManagedProc) KillTree() error {
	_ = f.stdinW.Close()
	_ = f.stdoutR.Close()
	_ = f.stderrR.Close()
	return nil
}

// startFakeCodexServer mimics real `codex app-server` NDJSON protocol including
// initialize, thread/start, turn/start, >64KB payload, streaming deltas, and approval request.
func startFakeCodexServer(t *testing.T) (*fakeManagedProc, chan string) {
	t.Helper()
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	approvalAns := make(chan string, 1)
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer stdoutW.Close()
		defer stderrW.Close()

		write := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = stdoutW.Write(append(b, '\n'))
		}

		reader := bufio.NewReaderSize(stdinR, 128*1024)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				var f Frame
				if json.Unmarshal(line, &f) != nil {
					continue
				}
				if f.Method == "" && len(f.ID) > 0 {
					var res struct {
						Decision string `json:"decision"`
					}
					_ = json.Unmarshal(f.Result, &res)
					approvalAns <- res.Decision
					write(map[string]any{
						"method": "turn/completed",
						"params": map[string]any{"threadId": "th-1", "turn": map[string]any{"id": "turn-1", "status": "completed"}},
					})
					continue
				}
				switch f.Method {
				case "initialize":
					write(map[string]any{"id": f.ID, "result": map[string]any{}})
				case "thread/start":
					write(map[string]any{"id": f.ID, "result": map[string]any{"thread": map[string]any{"id": "th-1"}}})
				case "turn/start":
					write(map[string]any{"id": f.ID, "result": map[string]any{"turn": map[string]any{"id": "turn-1", "status": "inProgress"}}})
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th-1", "turn": map[string]any{"id": "turn-1"}}})
					// Emit a >70KB delta chunk to verify we never hit bufio.Scanner's 64KB limit.
					big := strings.Repeat("x", 70*1024)
					write(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": "th-1", "turnId": "turn-1", "itemId": "it-1", "delta": "hello "}})
					write(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": "th-1", "turnId": "turn-1", "itemId": "it-1", "delta": big}})
					write(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": "th-1", "turnId": "turn-1", "item": map[string]any{"type": "agentMessage", "id": "it-1", "text": "hello " + big}}})
					write(map[string]any{
						"id":     "appr-42",
						"method": "item/commandExecution/requestApproval",
						"params": map[string]any{
							"threadId":           "th-1",
							"turnId":             "turn-1",
							"itemId":             "cmd-1",
							"command":            "go test ./...",
							"reason":             "run unit tests",
							"availableDecisions": []string{"accept", "decline"},
						},
					})
				}
			}
			if err != nil {
				return
			}
		}
	}()

	return &fakeManagedProc{stdinW: stdinW, stdoutR: stdoutR, stderrR: stderrR, done: done}, approvalAns
}

func TestCodexProviderStreamLargeFrameAndApproval(t *testing.T) {
	fake, approvalAns := startFakeCodexServer(t)
	prov := &Provider{
		DefaultBinary: "codex",
		SpawnFunc:     func(proc.Spec) (proc.ManagedProcess, error) { return fake, nil },
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sess, err := prov.StartSession(ctx, agent.SessionConfig{
		SessionID: "sess-1",
		WorkDir:   t.TempDir(),
		Model:     "gpt-5.3-codex",
		Effort:    "high",
	})
	if err != nil {
		t.Fatalf("StartSession failed: %v", err)
	}
	defer sess.Close()

	if sess.ProviderSessionID() != "th-1" {
		t.Fatalf("expected thread id th-1, got %q", sess.ProviderSessionID())
	}

	if _, err := sess.SendTurn(ctx, "run tests"); err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}

	var gotDelta strings.Builder
	var gotApproval *agent.ApprovalRequest
	var completed bool

	for !completed {
		select {
		case ev, ok := <-sess.Events():
			if !ok {
				t.Fatalf("events channel closed early")
			}
			switch ev.Kind {
			case agent.EventAssistantDelta:
				gotDelta.WriteString(ev.Text)
			case agent.EventApprovalReq:
				gotApproval = ev.Approval
				if err := sess.RespondApproval(ctx, ev.Approval.RequestID, "accept"); err != nil {
					t.Fatalf("RespondApproval failed: %v", err)
				}
			case agent.EventTurnCompleted:
				completed = true
			}
		case <-ctx.Done():
			t.Fatalf("timeout waiting for turn completion")
		}
	}

	if gotApproval == nil || gotApproval.Command != "go test ./..." {
		t.Fatalf("unexpected approval: %+v", gotApproval)
	}
	if len(gotDelta.String()) < 70*1024 {
		t.Fatalf("expected >70KB streamed text, got %d bytes", len(gotDelta.String()))
	}
	select {
	case dec := <-approvalAns:
		if dec != "accept" {
			t.Fatalf("expected approval decision accept, got %q", dec)
		}
	case <-time.After(time.Second):
		t.Fatalf("server never received approval response")
	}
}
