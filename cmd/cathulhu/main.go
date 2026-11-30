package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/sakiko999/cathulhu/internal/agent"
	"github.com/sakiko999/cathulhu/internal/runtime"
	"github.com/sakiko999/cathulhu/internal/store"
)

type chatMessage struct {
	id         int
	role       string // "user" | "assistant" | "system"
	text       string
	reasoning  string
	toolLog    string
	showReason bool
	showTools  bool
	done       bool
}

type desktopApp struct {
	rt  *runtime.Runtime
	win *mygo.Window

	// Layout & theme state
	darkMode       bool
	showInspector  bool
	leftWidth      float32
	inspectorWidth float32
	inspectorTab   int // 0=Tasks, 1=Mailbox, 2=Git

	// Domain state
	workspaces  []store.Workspace
	activeWSID  string
	sessions    []store.Session
	activeSID   string
	tasks       []store.Task
	mails       []store.MailMessage
	pendingAppr map[string]*agent.ApprovalRequest

	// Per-session chat messages kept in memory for instant equal-access switching
	messages map[string][]*chatMessage
	nextMsg  int
	list     ui.ListState
	md       markdown.Options

	// Git quick summary for active session's WorkDir
	gitStatusText string
	gitDiffText   string

	// UI inputs & modals
	sidebarQuery   string
	newWSPath      string
	chatInput      string
	spawnSpec      string
	spawnTierIdx   int // 0=flash, 1=smart
	spawnIsoIdx    int // 0=isolated, 1=shared
	showTiersModal bool
	showAddWSModal bool

	// Tier settings inputs
	smartModel     string
	smartEffortIdx int
	flashModel     string
	flashEffortIdx int
	statusMsg      string
}

func newDesktopApp(rt *runtime.Runtime) *desktopApp {
	cfg := rt.Config()
	a := &desktopApp{
		rt:             rt,
		darkMode:       true,
		showInspector:  true,
		leftWidth:      268,
		inspectorWidth: 336,
		pendingAppr:    make(map[string]*agent.ApprovalRequest),
		messages:       make(map[string][]*chatMessage),
		smartModel:     cfg.Tiers["smart"].Model,
		smartEffortIdx: effortStrToIdx(cfg.Tiers["smart"].Effort),
		flashModel:     cfg.Tiers["flash"].Model,
		flashEffortIdx: effortStrToIdx(cfg.Tiers["flash"].Effort),
	}
	a.reloadAll()
	a.refreshGitSummary()
	return a
}

func (a *desktopApp) reloadAll() {
	ws, err := a.rt.Store().ListWorkspaces()
	if err == nil {
		a.workspaces = ws
		if a.activeWSID == "" && len(ws) > 0 {
			a.activeWSID = ws[0].ID
		}
	}
	a.reloadWorkspace()
}

func (a *desktopApp) reloadWorkspace() {
	if a.activeWSID == "" {
		a.sessions = nil
		a.tasks = nil
		a.mails = nil
		a.activeSID = ""
		return
	}
	if sess, err := a.rt.Store().ListSessions(a.activeWSID); err == nil {
		a.sessions = sess
		found := false
		for _, s := range sess {
			if s.ID == a.activeSID {
				found = true
				break
			}
		}
		if !found {
			if len(sess) > 0 {
				a.activeSID = sess[0].ID
			} else {
				a.activeSID = ""
			}
		}
		for _, s := range sess {
			if _, ok := a.messages[s.ID]; !ok {
				a.loadJournal(s.ID)
			}
		}
	}
	if tasks, err := a.rt.Store().ListTasks(a.activeWSID); err == nil {
		a.tasks = tasks
	}
	if mails, err := a.rt.Store().ListWorkspaceMail(a.activeWSID, 40); err == nil {
		a.mails = mails
	}
}

func (a *desktopApp) loadJournal(sessionID string) {
	entries, err := a.rt.Store().ListJournal(sessionID, 200)
	if err != nil {
		return
	}
	var msgs []*chatMessage
	for _, e := range entries {
		a.nextMsg++
		role := e.Role
		if role == "" {
			role = e.Kind
		}
		msgs = append(msgs, &chatMessage{
			id:   a.nextMsg,
			role: role,
			text: e.Text,
			done: true,
		})
	}
	a.messages[sessionID] = msgs
}

func (a *desktopApp) handleEvent(ev agent.Event) {
	if a.win == nil {
		return
	}
	a.win.Update(func() {
		switch ev.Kind {
		case agent.EventTurnStarted:
			a.ensureStreamingReply(ev.SessionID)
		case agent.EventAssistantDelta:
			m := a.ensureStreamingReply(ev.SessionID)
			m.text += ev.Text
		case agent.EventReasoningDelta:
			m := a.ensureStreamingReply(ev.SessionID)
			m.reasoning += ev.Text
		case agent.EventToolOutput:
			m := a.ensureStreamingReply(ev.SessionID)
			m.toolLog += ev.Text
		case agent.EventAssistantDone:
			m := a.ensureStreamingReply(ev.SessionID)
			if ev.Text != "" {
				m.text = ev.Text
			}
			m.done = true
		case agent.EventApprovalReq:
			a.pendingAppr[ev.SessionID] = ev.Approval
		case agent.EventTurnCompleted:
			msgs := a.messages[ev.SessionID]
			if len(msgs) > 0 && msgs[len(msgs)-1].role == "assistant" {
				msgs[len(msgs)-1].done = true
			}
			delete(a.pendingAppr, ev.SessionID)
			a.reloadWorkspace()
			a.refreshGitSummary()
		case agent.EventError:
			a.nextMsg++
			a.messages[ev.SessionID] = append(a.messages[ev.SessionID], &chatMessage{
				id:   a.nextMsg,
				role: "system",
				text: "Error: " + ev.Text,
				done: true,
			})
		}
		a.reloadWorkspace()
	})
}

func (a *desktopApp) ensureStreamingReply(sessionID string) *chatMessage {
	msgs := a.messages[sessionID]
	if len(msgs) > 0 {
		last := msgs[len(msgs)-1]
		if last.role == "assistant" && !last.done {
			return last
		}
	}
	a.nextMsg++
	m := &chatMessage{id: a.nextMsg, role: "assistant", done: false}
	a.messages[sessionID] = append(msgs, m)
	return m
}

func (a *desktopApp) activeWorkspace() *store.Workspace {
	for i := range a.workspaces {
		if a.workspaces[i].ID == a.activeWSID {
			return &a.workspaces[i]
		}
	}
	return nil
}

func (a *desktopApp) activeSession() *store.Session {
	for i := range a.sessions {
		if a.sessions[i].ID == a.activeSID {
			return &a.sessions[i]
		}
	}
	return nil
}

func (a *desktopApp) coordinatorSessionID() string {
	if s := a.activeSession(); s != nil && s.Role == "coordinator" {
		return s.ID
	}
	for _, s := range a.sessions {
		if s.Role == "coordinator" {
			return s.ID
		}
	}
	return ""
}

func (a *desktopApp) fleetCounts() (running int, waiting int) {
	for _, s := range a.sessions {
		if s.Status == "running" {
			running++
		}
		if s.Status == "waiting_approval" || a.pendingAppr[s.ID] != nil {
			waiting++
		}
	}
	return running, waiting
}

func (a *desktopApp) view(c *ui.Context) {
	p := cathulhuPalette(a.darkMode)
	ui.Themed(c, p.theme).Fill().Children(func() {
		ui.Column(c).Fill().Background(p.theme.Background).Children(func() {
			a.topBarView(c, p)

			ui.Split(c, &a.leftWidth,
				func() { a.sidebarView(c, p) },
				func() {
					if a.showInspector {
						ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
							ui.Column(c).Grow(1).MinWidth(420).FillHeight().Children(func() {
								a.chatView(c, p)
							})
							ui.Column(c).Width(a.inspectorWidth).Shrink(0).FillHeight().BorderWidth(0, 0, 0, 1).BorderColor(p.theme.Border).Children(func() {
								a.inspectorView(c, p)
							})
						})
					} else {
						a.chatView(c, p)
					}
				},
			).Grow(1)
		})

		a.modalsView(c, p)
	})
}

func shortStatusLabel(s string) string {
	switch s {
	case "running":
		return "运行中"
	case "idle":
		return "空闲"
	case "waiting_approval":
		return "待审批"
	case "waiting_reply":
		return "等回复"
	case "blocked":
		return "阻塞"
	case "done", "completed":
		return "已完成"
	case "error", "failed":
		return "异常"
	default:
		return s
	}
}

func shortSessionName(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func shortenPath(p string, maxLen int) string {
	r := []rune(strings.TrimSpace(p))
	if len(r) <= maxLen {
		return string(r)
	}
	return "..." + string(r[len(r)-(maxLen-3):])
}

func statusTextf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

func main() {
	rt, err := runtime.New(runtime.Options{})
	if err != nil {
		log.Fatalf("init cathulhu runtime: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	}()

	app := newDesktopApp(rt)
	unsub := rt.Subscribe(app.handleEvent)
	defer unsub()

	mygo.App.WhenReady(func() {
		app.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "Cathulhu",
			Width:   1440,
			Height:  900,
			Content: ui.View(app.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
