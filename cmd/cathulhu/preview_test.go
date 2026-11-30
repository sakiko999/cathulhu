package main

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/sakiko999/cathulhu/internal/agent"
	"github.com/sakiko999/cathulhu/internal/runtime"
	"github.com/sakiko999/cathulhu/internal/store"
)

// TestRenderMainUIPreview renders the real MyGo native UI headlessly into a PNG
// so layout, contrast, spacing, and hierarchy can be verified without a display.
func TestRenderMainUIPreview(t *testing.T) {
	tmp := t.TempDir()
	rt, err := runtime.New(runtime.Options{
		DataDir: filepath.Join(tmp, "data"),
		IPCAddr: filepath.Join(tmp, "cathulhu.sock"),
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close(context.Background())

	ws := store.Workspace{ID: "ws-demo", Name: "cathulhu-core", RootPath: `C:\dev\cathulhu`, Kind: "git"}
	_ = rt.Store().CreateWorkspace(ws)

	coord := store.Session{
		ID: "sess-main", WorkspaceID: ws.ID, Title: "主调度 · Smart", Role: "coordinator",
		Tier: "smart", Provider: "codex", Model: "gpt-5.3-codex", Effort: "high",
		WorkDir: ws.RootPath, Status: "running",
	}
	w1 := store.Session{
		ID: "sess-w1", WorkspaceID: ws.ID, ParentSessionID: coord.ID, Title: "补齐 auth 边界单测",
		Role: "worker", Tier: "flash", Provider: "codex", Model: "gpt-5.3-codex-mini", Effort: "low",
		WorkDir: ws.RootPath, Branch: "cathulhu/auth-tests", Status: "running",
	}
	w2 := store.Session{
		ID: "sess-w2", WorkspaceID: ws.ID, ParentSessionID: coord.ID, Title: "审查 IPC 并发安全",
		Role: "worker", Tier: "smart", Provider: "codex", Model: "gpt-5.3-codex", Effort: "high",
		WorkDir: ws.RootPath, Branch: "cathulhu/ipc-review", Status: "done",
	}
	_ = rt.Store().CreateSession(coord)
	_ = rt.Store().CreateSession(w1)
	_ = rt.Store().CreateSession(w2)

	_ = rt.Store().CreateTask(store.Task{
		ID: "task-81a2", WorkspaceID: ws.ID, CoordinatorSessionID: coord.ID, WorkerSessionID: w1.ID,
		Tier: "flash", Spec: "为 auth 模块补齐过期 token 与签名伪造边界单测", Branch: "cathulhu/auth-tests", Status: "running",
	})
	_ = rt.Store().CreateTask(store.Task{
		ID: "task-9c44", WorkspaceID: ws.ID, CoordinatorSessionID: coord.ID, WorkerSessionID: w2.ID,
		Tier: "smart", Spec: "审查 Named Pipe 服务端在高频并发下的锁竞争问题", Branch: "cathulhu/ipc-review",
		Status: "completed", Summary: "已定位 1 处潜在竞态并提交修复补丁",
	})
	_, _ = rt.Store().InsertMail(store.MailMessage{
		ID: "mail-1", WorkspaceID: ws.ID, TaskID: "task-9c44",
		FromSessionID: w2.ID, ToSessionID: coord.ID, Kind: "done",
		Body: "已完成 IPC 并发审查，修复了 pending map 锁释放顺序。", DeliveryState: "delivered",
	})

	app := newDesktopApp(rt)
	app.activeWSID = ws.ID
	app.activeSID = coord.ID
	app.reloadWorkspace()
	app.messages[coord.ID] = []*chatMessage{
		{id: 1, role: "user", text: "把认证模块的边界单测和 IPC 并发审查拆给两个助手并行做，完成后汇总给我。", done: true},
		{
			id: 2, role: "assistant", done: true,
			reasoning: "任务可拆分为两个无文件冲突的子任务：单测编写适合 flash 档位隔离 worktree，并发审查需要高推理适合 smart 档位。",
			text:      "已拆分为两个并行子任务并派发：\n\n1. **`task-81a2`（flash · isolated worktree）**：正在 `cathulhu/auth-tests` 分支编写边界单测。\n2. **`task-9c44`（smart · completed）**：已完成审查并定位了 `pending` map 锁释放顺序问题。\n\n等待 `task-81a2` 完工后我会统一执行测试并合并。",
		},
	}
	app.pendingAppr[coord.ID] = &agent.ApprovalRequest{
		RequestID:          "appr-1",
		Command:            "go test -race ./internal/orchestration/...",
		Reason:             "验证 IPC 并发修复补丁无数据竞争",
		AvailableDecisions: []string{"accept", "decline", "cancel"},
	}

	img := ui.Render(app.view, 1440, 900, 1)
	if img == nil || img.Bounds().Dx() != 1440 {
		t.Fatalf("unexpected rendered image: %v", img)
	}
	if outPath := os.Getenv("CATHULHU_PREVIEW_PNG"); outPath != "" {
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create preview png: %v", err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("encode png: %v", err)
		}
	}
}
