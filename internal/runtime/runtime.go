package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/sakiko999/cathulhu/internal/agent"
	"github.com/sakiko999/cathulhu/internal/agent/codex"
	"github.com/sakiko999/cathulhu/internal/config"
	"github.com/sakiko999/cathulhu/internal/orchestration"
	"github.com/sakiko999/cathulhu/internal/platform/ipc"
	"github.com/sakiko999/cathulhu/internal/store"
	"github.com/sakiko999/cathulhu/internal/worktree"
)

// Runtime is the UI-free core daemon that owns SQLite, providers, live sessions,
// turn queueing/delivery, and the local orchestration IPC server.
type Runtime struct {
	mu        sync.RWMutex
	cfg       config.Config
	store     *store.Store
	registry  *agent.Registry
	engine    *orchestration.Engine
	ipcServer *orchestration.IPCServer
	ipcAddr   string

	liveMu   sync.Mutex
	live     map[string]*liveSession
	subsMu   sync.RWMutex
	subs     map[int]func(agent.Event)
	nextSub  int
}

type liveSession struct {
	mu          sync.Mutex
	handle      agent.SessionHandle
	busy        bool
	queuedTurns []string
}

type Options struct {
	DataDir   string
	IPCAddr   string
	Providers []agent.Provider
}

func New(opts Options) (*Runtime, error) {
	cfg, err := config.Load(opts.DataDir)
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(cfg.DataDir, "cathulhu.db")
	st, err := store.Open(dbPath)
	if err != nil {
		return nil, err
	}

	reg := agent.NewRegistry()
	if len(opts.Providers) == 0 {
		reg.Register(codex.NewProvider())
	} else {
		for _, p := range opts.Providers {
			reg.Register(p)
		}
	}

	ipcAddr := opts.IPCAddr
	if ipcAddr == "" {
		ipcAddr = ipc.DefaultAddress("default")
	}

	rt := &Runtime{
		cfg:      cfg,
		store:    st,
		registry: reg,
		ipcAddr:  ipcAddr,
		live:     make(map[string]*liveSession),
		subs:     make(map[int]func(agent.Event)),
	}
	rt.engine = orchestration.NewEngine(st, rt.Config, rt)
	rt.ipcServer = orchestration.NewIPCServer(ipcAddr, rt.engine, st)
	if err := rt.ipcServer.Start(); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("start orchestration ipc server: %w", err)
	}
	return rt, nil
}

func (r *Runtime) Close(ctx context.Context) error {
	r.liveMu.Lock()
	for _, ls := range r.live {
		_ = ls.handle.Close()
	}
	r.live = make(map[string]*liveSession)
	r.liveMu.Unlock()

	if r.ipcServer != nil {
		_ = r.ipcServer.Close(ctx)
	}
	return r.store.Close()
}

func (r *Runtime) Store() *store.Store                { return r.store }
func (r *Runtime) Engine() *orchestration.Engine      { return r.engine }
func (r *Runtime) IPCAddr() string                    { return r.ipcAddr }
func (r *Runtime) Registry() *agent.Registry          { return r.registry }

func (r *Runtime) Config() config.Config {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

func (r *Runtime) UpdateConfig(cfg config.Config) error {
	r.mu.Lock()
	cfg.DataDir = r.cfg.DataDir
	r.cfg = cfg
	r.mu.Unlock()
	return config.Save(cfg)
}

// Subscribe registers a listener for all live agent events (used by MyGo UI).
func (r *Runtime) Subscribe(fn func(agent.Event)) (unsubscribe func()) {
	r.subsMu.Lock()
	id := r.nextSub
	r.nextSub++
	r.subs[id] = fn
	r.subsMu.Unlock()
	return func() {
		r.subsMu.Lock()
		delete(r.subs, id)
		r.subsMu.Unlock()
	}
}

func (r *Runtime) broadcast(ev agent.Event) {
	r.subsMu.RLock()
	fns := make([]func(agent.Event), 0, len(r.subs))
	for _, fn := range r.subs {
		fns = append(fns, fn)
	}
	r.subsMu.RUnlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// AddWorkspace registers a Git repository or plain folder workspace.
func (r *Runtime) AddWorkspace(ctx context.Context, rootPath string) (store.Workspace, error) {
	abs, err := filepath.Abs(rootPath)
	if err != nil {
		return store.Workspace{}, err
	}
	kind := worktree.DetectKind(ctx, abs)
	ws := store.Workspace{
		ID:       "ws-" + shortID(),
		Name:     filepath.Base(abs),
		RootPath: abs,
		Kind:     kind,
	}
	if err := r.store.CreateWorkspace(ws); err != nil {
		return store.Workspace{}, err
	}
	return ws, nil
}

// CreateCoordinatorSession creates the primary coordinator agent for a workspace.
func (r *Runtime) CreateCoordinatorSession(ctx context.Context, workspaceID, tier, title string) (store.Session, error) {
	ws, err := r.store.GetWorkspace(workspaceID)
	if err != nil {
		return store.Session{}, err
	}
	cfg := r.Config()
	if tier == "" {
		tier = cfg.DefaultCoordinator
	}
	tierCfg, ok := cfg.Tiers[tier]
	if !ok {
		return store.Session{}, fmt.Errorf("unknown tier %q", tier)
	}
	if title == "" {
		title = fmt.Sprintf("Coordinator (%s)", tier)
	}
	sess := store.Session{
		ID:          "sess-" + shortID(),
		WorkspaceID: ws.ID,
		Title:       title,
		Role:        "coordinator",
		Tier:        tier,
		Provider:    tierCfg.Provider,
		Model:       tierCfg.Model,
		Effort:      tierCfg.Effort,
		WorkDir:     ws.RootPath,
		Status:      "idle",
	}
	if err := r.store.CreateSession(sess); err != nil {
		return store.Session{}, err
	}
	return sess, nil
}

// StartWorkerSession satisfies orchestration.SessionLauncher.
func (r *Runtime) StartWorkerSession(ctx context.Context, req orchestration.WorkerLaunchRequest) (store.Session, error) {
	sess := store.Session{
		ID:              "sess-" + shortID(),
		WorkspaceID:     req.WorkspaceID,
		ParentSessionID: req.ParentSessionID,
		Title:           req.Title,
		Role:            "worker",
		Tier:            req.Tier,
		Provider:        req.TierCfg.Provider,
		Model:           req.TierCfg.Model,
		Effort:          req.TierCfg.Effort,
		WorkDir:         req.WorkDir,
		Branch:          req.Branch,
		Status:          "running",
	}
	if err := r.store.CreateSession(sess); err != nil {
		return store.Session{}, err
	}
	if err := r.DeliverTurn(ctx, sess.ID, req.InitialPrompt); err != nil {
		_ = r.store.UpdateSessionStatus(sess.ID, "error")
		return sess, err
	}
	return sess, nil
}

// SendUserMessage sends a chat message from the user to ANY session (coordinator or worker).
func (r *Runtime) SendUserMessage(ctx context.Context, sessionID, text string) error {
	return r.DeliverTurn(ctx, sessionID, text)
}

// DeliverTurn starts the session lazily if needed, queues if busy, or immediately dispatches a turn.
func (r *Runtime) DeliverTurn(ctx context.Context, sessionID, text string) error {
	ls, err := r.ensureLiveSession(ctx, sessionID)
	if err != nil {
		return err
	}
	_, _ = r.store.AppendJournal(store.JournalEntry{
		SessionID: sessionID,
		Kind:      "user",
		Role:      "user",
		Text:      text,
	})

	ls.mu.Lock()
	if ls.busy {
		ls.queuedTurns = append(ls.queuedTurns, text)
		ls.mu.Unlock()
		return nil
	}
	ls.busy = true
	ls.mu.Unlock()

	_ = r.store.UpdateSessionStatus(sessionID, "running")
	if _, err := ls.handle.SendTurn(ctx, text); err != nil {
		ls.mu.Lock()
		ls.busy = false
		ls.mu.Unlock()
		_ = r.store.UpdateSessionStatus(sessionID, "error")
		return err
	}
	return nil
}

func (r *Runtime) InterruptSession(ctx context.Context, sessionID string) error {
	r.liveMu.Lock()
	ls, ok := r.live[sessionID]
	r.liveMu.Unlock()
	if !ok {
		return nil
	}
	return ls.handle.Interrupt(ctx)
}

func (r *Runtime) RespondApproval(ctx context.Context, sessionID, requestID, decision string) error {
	r.liveMu.Lock()
	ls, ok := r.live[sessionID]
	r.liveMu.Unlock()
	if !ok {
		return fmt.Errorf("session %q is not running", sessionID)
	}
	_ = r.store.UpdateSessionStatus(sessionID, "running")
	return ls.handle.RespondApproval(ctx, requestID, decision)
}

func (r *Runtime) ensureLiveSession(ctx context.Context, sessionID string) (*liveSession, error) {
	r.liveMu.Lock()
	if existing, ok := r.live[sessionID]; ok {
		r.liveMu.Unlock()
		return existing, nil
	}
	r.liveMu.Unlock()

	sess, err := r.store.GetSession(sessionID)
	if err != nil {
		return nil, err
	}
	prov, err := r.registry.Get(sess.Provider)
	if err != nil {
		return nil, err
	}
	cfg := r.Config()
	tierCfg := cfg.Tiers[sess.Tier]

	env := []string{
		"CATHULHU_IPC_ADDR=" + r.ipcAddr,
		"CATHULHU_SESSION_ID=" + sess.ID,
		"CATHULHU_WORKSPACE_ID=" + sess.WorkspaceID,
		"CATHULHU_ROLE=" + sess.Role,
	}

	handle, err := prov.StartSession(ctx, agent.SessionConfig{
		SessionID:         sess.ID,
		WorkspaceID:       sess.WorkspaceID,
		Role:              sess.Role,
		Tier:              sess.Tier,
		WorkDir:           sess.WorkDir,
		Model:             sess.Model,
		Effort:            sess.Effort,
		Binary:            tierCfg.Binary,
		ProviderSessionID: sess.ProviderSessionID,
		ExtraEnv:          env,
	})
	if err != nil {
		return nil, err
	}

	if pid := handle.ProviderSessionID(); pid != "" {
		_ = r.store.UpdateProviderSessionID(sess.ID, pid)
	}

	ls := &liveSession{handle: handle}
	r.liveMu.Lock()
	r.live[sessionID] = ls
	r.liveMu.Unlock()

	go r.consumeEvents(sessionID, ls)
	return ls, nil
}

func (r *Runtime) consumeEvents(sessionID string, ls *liveSession) {
	for ev := range ls.handle.Events() {
		switch ev.Kind {
		case agent.EventThreadReady:
			if ev.ProviderSessionID != "" {
				_ = r.store.UpdateProviderSessionID(sessionID, ev.ProviderSessionID)
			}
		case agent.EventAssistantDone:
			if ev.Text != "" {
				_, _ = r.store.AppendJournal(store.JournalEntry{
					SessionID: sessionID,
					TurnID:    ev.TurnID,
					Kind:      "assistant",
					Role:      "assistant",
					Text:      ev.Text,
				})
			}
		case agent.EventApprovalReq:
			_ = r.store.UpdateSessionStatus(sessionID, "waiting_approval")
		case agent.EventTurnCompleted:
			ls.mu.Lock()
			var next string
			if len(ls.queuedTurns) > 0 {
				next = ls.queuedTurns[0]
				ls.queuedTurns = ls.queuedTurns[1:]
			} else {
				ls.busy = false
			}
			ls.mu.Unlock()

			if next != "" {
				go func(prompt string) {
					_, _ = ls.handle.SendTurn(context.Background(), prompt)
				}(next)
			} else {
				_ = r.store.UpdateSessionStatus(sessionID, "idle")
			}
		case agent.EventProcessExited:
			r.liveMu.Lock()
			delete(r.live, sessionID)
			r.liveMu.Unlock()
		}
		r.broadcast(ev)
	}
}

func shortID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
