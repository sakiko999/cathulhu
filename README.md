# Cathulhu (v1)

Windows 优先、基于纯 Go 与 [MyGo](https://mygo.run/) 原生 GPU UI 的单工作区多 Agent 自动化编排桌面端。初版专注 OpenAI **Codex**（`codex app-server`），通过统一 `AgentProvider` 抽象为后续接入 Claude Code / ACP 等 Agent 预留无痛扩展口。

## 核心特性（v1）

- **纯原生 Chat UI（平权切换）**：基于 MyGo 原生 UI 与流式 Markdown（`ui/markdown`），工作区内所有 Agent（主 Agent + 辅助 Agent）平权展示，点击任意会话即可查看或直接对话。
- **极简两档配置（`smart` / `flash`）**：无需预设复杂角色模板，用户可在界面或 `%APPDATA%\cathulhu\cathulhu.json` 中自由绑定 `smart` 与 `flash` 对应的 `provider`、`model` 与 `effort`。
- **极薄多 Agent 编排层（CLI + SQLite 异步邮箱 + Turn 唤醒）**：
  - 零常驻 MCP Tool Schema 开销，提供 `cathulhu-cli` 6 条极简命令：`spawn` / `send` / `ask` / `reply` / `done` / `status`。
  - 宿主通过环境变量注入只读 `CATHULHU_SESSION_ID` 鉴权，事件驱动唤醒（`status` 永不唤醒防乒乓死循环），支持 Git Worktree 隔离写入与普通文件夹共享。
- **Windows 工程底座 + 跨平台预留**：
  - `internal/platform/proc`：Windows 使用 Job Object（`KILL_ON_JOB_CLOSE` + `CREATE_NO_WINDOW`）与 `.cmd` shim 封装，防止孤儿进程锁死 Worktree。
  - `internal/platform/ipc`：Windows 使用 Named Pipe（`\\.\pipe\cathulhu-default`），非 Windows 自动切换 Unix Domain Socket。
  - `internal/store`：纯 Go 无 cgo SQLite（`modernc.org/sqlite`）。

## Windows 快速构建与运行

前置依赖：Go 1.27+、已安装并登录 `codex` CLI、Git。

```powershell
# 1. 下载依赖并运行单元测试
go mod tidy
go test ./...

# 2. 构建桌面端与编排 CLI（确保 cathulhu-cli.exe 在 PATH 中，供 Agent 调用）
go build -o bin\cathulhu.exe .\cmd\cathulhu
go build -o bin\cathulhu-cli.exe .\cmd\cathulhu-cli

# 3. 启动桌面端
.\bin\cathulhu.exe
```

## 编排 CLI 用法（供主/辅 Agent 在工作区内互相调用）

```powershell
# 主 Agent 派发一个 flash 档位辅助 Agent 到独立 Git Worktree
cathulhu-cli spawn --tier flash --worktree isolated --name auth-tests --spec "为 auth 模块补齐边界单测"

# 辅助 Agent 遇阻提问（随后结束本轮 Turn，Cathulhu 自动唤醒主 Agent）
cathulhu-cli ask --body "是否需要兼容旧版 token 格式？"

# 主 Agent 回复并唤醒等待中的辅助 Agent
cathulhu-cli reply --id mail-xxxxxxxx --body "不需要，直接移除旧格式"

# 辅助 Agent 完工汇报（自动更新任务状态并唤醒主 Agent）
cathulhu-cli done --outcome succeeded --summary "已完成 5 组单测，见 auth_test.go"
```

## 扩展新 Agent（如 Claude Code / ACP）

在 `internal/agent/<provider>/` 下实现 `agent.Provider` 与 `agent.SessionHandle` 接口，在 `internal/runtime/runtime.go` 中注册并在 `cathulhu.json` 的 `tiers.smart` / `tiers.flash` 中切换 `provider` 即可，UI 与编排层零改动。
