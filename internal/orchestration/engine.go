package orchestration

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/sakiko999/cathulhu/internal/config"
	"github.com/sakiko999/cathulhu/internal/store"
	"github.com/sakiko999/cathulhu/internal/worktree"
)

// SessionLauncher is satisfied by runtime.Runtime so orchestration stays decoupled from provider details.
type SessionLauncher interface {
	StartWorkerSession(ctx context.Context, req WorkerLaunchRequest) (store.Session, error)
	DeliverTurn(ctx context.Context, sessionID string, text string) error
}

type WorkerLaunchRequest struct {
	WorkspaceID     string
	ParentSessionID string
	TaskID          string
	Title           string
	Tier            string
	TierCfg         config.TierConfig
	WorkDir         string
	Branch          string
	InitialPrompt   string
}

type SpawnRequest struct {
	Tier     string `json:"tier"`     // "smart" | "flash"
	Worktree string `json:"worktree"` // "shared" | "isolated"
	Name     string `json:"name,omitempty"`
	Spec     string `json:"spec"`
}

type SpawnResult struct {
	TaskID          string `json:"task_id"`
	WorkerSessionID string `json:"worker_session_id"`
	Tier            string `json:"tier"`
	WorkDir         string `json:"work_dir"`
	Branch          string `json:"branch,omitempty"`
}

type Engine struct {
	store    *store.Store
	getCfg   func() config.Config
	launcher SessionLauncher
}

func NewEngine(st *store.Store, getCfg func() config.Config, launcher SessionLauncher) *Engine {
	return &Engine{
		store:    st,
		getCfg:   getCfg,
		launcher: launcher,
	}
}

// SpawnWorker launches a smart/flash helper agent inside the coordinator's workspace.
func (e *Engine) SpawnWorker(ctx context.Context, callerSessionID string, req SpawnRequest) (SpawnResult, error) {
	caller, err := e.store.GetSession(callerSessionID)
	if err != nil {
		return SpawnResult{}, fmt.Errorf("unknown caller session %q: %w", callerSessionID, err)
	}
	if caller.Role != "coordinator" {
		return SpawnResult{}, fmt.Errorf("only coordinator sessions may spawn workers (caller role=%q)", caller.Role)
	}
	ws, err := e.store.GetWorkspace(caller.WorkspaceID)
	if err != nil {
		return SpawnResult{}, err
	}

	tier := strings.TrimSpace(req.Tier)
	if tier == "" {
		tier = "flash"
	}
	cfg := e.getCfg()
	tierCfg, ok := cfg.Tiers[tier]
	if !ok {
		return SpawnResult{}, fmt.Errorf("unknown tier %q (configured tiers: smart, flash)", tier)
	}
	if strings.TrimSpace(req.Spec) == "" {
		return SpawnResult{}, fmt.Errorf("spec is required")
	}

	// Enforce max parallel running workers per workspace.
	if cfg.MaxParallelWorkers > 0 {
		tasks, err := e.store.ListTasks(ws.ID)
		if err == nil {
			running := 0
			for _, t := range tasks {
				if t.Status == "running" {
					running++
				}
			}
			if running >= cfg.MaxParallelWorkers {
				return SpawnResult{}, fmt.Errorf("max_parallel_workers (%d) reached in workspace", cfg.MaxParallelWorkers)
			}
		}
	}

	taskID := "task-" + shortID()
	workDir := ws.RootPath
	branch := ""
	if strings.EqualFold(req.Worktree, "isolated") && ws.Kind == "git" {
		name := req.Name
		if name == "" {
			name = taskID
		}
		var wtErr error
		workDir, branch, wtErr = worktree.CreateIsolated(ctx, ws.RootPath, name)
		if wtErr != nil {
			return SpawnResult{}, wtErr
		}
	}

	title := req.Name
	if title == "" {
		title = fmt.Sprintf("[%s] %s", tier, truncate(req.Spec, 36))
	}

	preamble := buildWorkerPreamble(taskID, tier, workDir, branch, req.Spec)
	workerSess, err := e.launcher.StartWorkerSession(ctx, WorkerLaunchRequest{
		WorkspaceID:     ws.ID,
		ParentSessionID: caller.ID,
		TaskID:          taskID,
		Title:           title,
		Tier:            tier,
		TierCfg:         tierCfg,
		WorkDir:         workDir,
		Branch:          branch,
		InitialPrompt:   preamble,
	})
	if err != nil {
		return SpawnResult{}, err
	}

	task := store.Task{
		ID:                   taskID,
		WorkspaceID:          ws.ID,
		CoordinatorSessionID: caller.ID,
		WorkerSessionID:      workerSess.ID,
		Tier:                 tier,
		Spec:                 req.Spec,
		WorkDir:              workDir,
		Branch:               branch,
		Status:               "running",
	}
	if err := e.store.CreateTask(task); err != nil {
		return SpawnResult{}, err
	}

	_, _ = e.store.InsertMail(store.MailMessage{
		ID:            "mail-" + shortID(),
		WorkspaceID:   ws.ID,
		TaskID:        taskID,
		FromSessionID: caller.ID,
		ToSessionID:   workerSess.ID,
		Kind:          "dispatch",
		Body:          req.Spec,
		DeliveryState: "delivered",
	})

	return SpawnResult{
		TaskID:          taskID,
		WorkerSessionID: workerSess.ID,
		Tier:            tier,
		WorkDir:         workDir,
		Branch:          branch,
	}, nil
}

// Send delivers a message to another session in the same workspace.
// Messages of kind "status" are persisted for observability but NEVER wake the recipient.
func (e *Engine) Send(ctx context.Context, callerSessionID, toSessionID, kind, body, opID string) (store.MailMessage, error) {
	caller, err := e.store.GetSession(callerSessionID)
	if err != nil {
		return store.MailMessage{}, err
	}
	target, err := e.store.GetSession(toSessionID)
	if err != nil {
		return store.MailMessage{}, err
	}
	if caller.WorkspaceID != target.WorkspaceID {
		return store.MailMessage{}, fmt.Errorf("cross-workspace send refused")
	}
	if kind == "" {
		kind = "message"
	}

	msg := store.MailMessage{
		ID:            "mail-" + shortID(),
		WorkspaceID:   caller.WorkspaceID,
		FromSessionID: caller.ID,
		ToSessionID:   target.ID,
		Kind:          kind,
		Body:          body,
		OperationID:   opID,
		DeliveryState: "pending",
	}
	inserted, err := e.store.InsertMail(msg)
	if err != nil {
		return store.MailMessage{}, err
	}
	if !inserted {
		return msg, nil
	}

	// Never wake on "status" to eliminate infinite polite ping-pong loops.
	if kind == "status" {
		_ = e.store.MarkMailDelivered(msg.ID)
		msg.DeliveryState = "delivered"
		return msg, nil
	}

	wakePrompt := fmt.Sprintf("[Cathulhu Mail %s | from=%s (%s) | kind=%s]\n%s", msg.ID, caller.Title, caller.ID, kind, body)
	if err := e.launcher.DeliverTurn(ctx, target.ID, wakePrompt); err != nil {
		return msg, err
	}
	_ = e.store.MarkMailDelivered(msg.ID)
	msg.DeliveryState = "delivered"
	return msg, nil
}

// Ask lets a worker ask its coordinator a question and wait asynchronously.
func (e *Engine) Ask(ctx context.Context, workerSessionID, question, opID string) (store.MailMessage, error) {
	task, err := e.store.GetTaskByWorkerSession(workerSessionID)
	if err != nil {
		return store.MailMessage{}, fmt.Errorf("no active task found for worker %q: %w", workerSessionID, err)
	}
	_ = e.store.UpdateTaskStatus(task.ID, "blocked", "waiting for coordinator answer")
	_ = e.store.UpdateSessionStatus(workerSessionID, "waiting_reply")

	msg := store.MailMessage{
		ID:            "mail-" + shortID(),
		WorkspaceID:   task.WorkspaceID,
		TaskID:        task.ID,
		FromSessionID: workerSessionID,
		ToSessionID:   task.CoordinatorSessionID,
		Kind:          "question",
		Body:          question,
		OperationID:   opID,
		DeliveryState: "pending",
	}
	inserted, err := e.store.InsertMail(msg)
	if err != nil || !inserted {
		return msg, err
	}

	wake := fmt.Sprintf(
		"[Cathulhu Worker Question | mail_id=%s | task=%s | worker=%s]\n%s\n\nAnswer via: cathulhu-cli reply --id %s --body \"<answer>\"",
		msg.ID, task.ID, workerSessionID, question, msg.ID,
	)
	if err := e.launcher.DeliverTurn(ctx, task.CoordinatorSessionID, wake); err != nil {
		return msg, err
	}
	_ = e.store.MarkMailDelivered(msg.ID)
	msg.DeliveryState = "delivered"
	return msg, nil
}

// Reply answers a prior question mail and wakes the waiting worker.
func (e *Engine) Reply(ctx context.Context, callerSessionID, mailID, answer, opID string) (store.MailMessage, error) {
	orig, err := e.store.GetMail(mailID)
	if err != nil {
		return store.MailMessage{}, err
	}
	if orig.TaskID != "" {
		_ = e.store.UpdateTaskStatus(orig.TaskID, "running", "")
	}
	msg := store.MailMessage{
		ID:            "mail-" + shortID(),
		WorkspaceID:   orig.WorkspaceID,
		TaskID:        orig.TaskID,
		FromSessionID: callerSessionID,
		ToSessionID:   orig.FromSessionID,
		Kind:          "reply",
		Body:          answer,
		OperationID:   opID,
		DeliveryState: "pending",
	}
	inserted, err := e.store.InsertMail(msg)
	if err != nil || !inserted {
		return msg, err
	}

	wake := fmt.Sprintf("[Cathulhu Reply to %s]\n%s", mailID, answer)
	if err := e.launcher.DeliverTurn(ctx, orig.FromSessionID, wake); err != nil {
		return msg, err
	}
	_ = e.store.MarkMailDelivered(msg.ID)
	msg.DeliveryState = "delivered"
	return msg, nil
}

// Done settles a worker's task and wakes the coordinator with a compact summary.
func (e *Engine) Done(ctx context.Context, workerSessionID, outcome, summary, opID string) (store.MailMessage, error) {
	task, err := e.store.GetTaskByWorkerSession(workerSessionID)
	if err != nil {
		return store.MailMessage{}, fmt.Errorf("no task found for worker %q: %w", workerSessionID, err)
	}
	status := "completed"
	if strings.EqualFold(outcome, "failed") {
		status = "failed"
	}
	if err := e.store.UpdateTaskStatus(task.ID, status, summary); err != nil {
		return store.MailMessage{}, err
	}
	_ = e.store.UpdateSessionStatus(workerSessionID, "done")

	msg := store.MailMessage{
		ID:            "mail-" + shortID(),
		WorkspaceID:   task.WorkspaceID,
		TaskID:        task.ID,
		FromSessionID: workerSessionID,
		ToSessionID:   task.CoordinatorSessionID,
		Kind:          "done",
		Body:          summary,
		OperationID:   opID,
		DeliveryState: "pending",
	}
	inserted, err := e.store.InsertMail(msg)
	if err != nil || !inserted {
		return msg, err
	}

	loc := task.WorkDir
	if task.Branch != "" {
		loc = fmt.Sprintf("%s (branch: %s)", task.WorkDir, task.Branch)
	}
	wake := fmt.Sprintf(
		"[Cathulhu Worker Done | task=%s | tier=%s | status=%s | dir=%s]\n%s",
		task.ID, task.Tier, status, loc, summary,
	)
	if err := e.launcher.DeliverTurn(ctx, task.CoordinatorSessionID, wake); err != nil {
		return msg, err
	}
	_ = e.store.MarkMailDelivered(msg.ID)
	msg.DeliveryState = "delivered"
	return msg, nil
}

func buildWorkerPreamble(taskID, tier, workDir, branch, spec string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are a Cathulhu worker agent (task=%s, tier=%s, dir=%s", taskID, tier, workDir)
	if branch != "" {
		fmt.Fprintf(&b, ", branch=%s", branch)
	}
	b.WriteString(").\n")
	b.WriteString("Focus strictly on the task below. When blocked, run: cathulhu-cli ask --body \"<question>\" and end your turn.\n")
	b.WriteString("When finished, run: cathulhu-cli done --outcome succeeded --summary \"<concise result + modified files>\" and end your turn.\n\n")
	b.WriteString("Task:\n")
	b.WriteString(spec)
	return b.String()
}

func shortID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func truncate(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen]) + "..."
}
