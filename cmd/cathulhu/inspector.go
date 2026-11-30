package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sakiko999/cathulhu/internal/orchestration"
	"github.com/sakiko999/cathulhu/internal/worktree"
)

func (a *desktopApp) inspectorView(c *ui.Context, p palette) {
	t := p.theme
	ui.Column(c).Fill().Background(p.railBg).Padding(12).Gap(12).Children(func() {
		ui.Tabs(c, &a.inspectorTab, "任务编排", "邮箱事件", "Git 变更")

		switch a.inspectorTab {
		case 0:
			a.tasksInspectorTab(c, p)
		case 1:
			a.mailboxInspectorTab(c, p)
		default:
			a.gitInspectorTab(c, p)
		}

		ui.Divider(c)
		ui.Textf(c, "IPC: %s", shortenPath(a.rt.IPCAddr(), 34)).FontSize(11).TextColor(t.TextMuted)
	})
}

func (a *desktopApp) tasksInspectorTab(c *ui.Context, p palette) {
	t := p.theme
	sess := a.activeSession()

	// Dispatch helper card (available when coordinator is selected or exists in workspace)
	coordID := a.coordinatorSessionID()
	if coordID != "" {
		ui.Column(c).Padding(10, 12).Radius(10).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(8).Children(func() {
			ui.Text(c, "派发辅助 Agent").FontSize(12).Bold()
			ui.Row(c).Gap(6).Children(func() {
				ui.Segmented(c, &a.spawnTierIdx, "flash", "smart").Label("档位")
				ui.Segmented(c, &a.spawnIsoIdx, "隔离分支", "共享目录").Label("工作区")
			})
			ui.TextArea(c, &a.spawnSpec).Placeholder("输入清晰的子任务描述与验收标准...").Height(62)
			canSpawn := strings.TrimSpace(a.spawnSpec) != ""
			if ui.PrimaryButton(c, "派发任务").Disabled(!canSpawn).Clicked() && canSpawn {
				tier := "flash"
				if a.spawnTierIdx == 1 {
					tier = "smart"
				}
				wt := "isolated"
				if a.spawnIsoIdx == 1 {
					wt = "shared"
				}
				spec := strings.TrimSpace(a.spawnSpec)
				a.spawnSpec = ""
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
					defer cancel()
					res, err := a.rt.Engine().SpawnWorker(ctx, coordID, orchestration.SpawnRequest{
						Tier:     tier,
						Worktree: wt,
						Spec:     spec,
					})
					if a.win != nil {
						a.win.Update(func() {
							if err != nil {
								a.statusMsg = "派发失败: " + err.Error()
							} else {
								a.statusMsg = fmt.Sprintf("已派发 %s (%s)", res.TaskID, res.Tier)
								a.reloadWorkspace()
							}
						})
					}
				}()
			}
		})
	} else if sess == nil {
		ui.Text(c, "打开工作区后即可编排多 Agent 任务。").FontSize(12).TextColor(t.TextMuted)
	}

	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Textf(c, "工作流任务 (%d)", len(a.tasks)).FontSize(11).Bold().TextColor(t.TextMuted).Grow(1)
	})

	ui.Scroll(c).Grow(1).Children(func() {
		ui.Column(c).Gap(8).Children(func() {
			if len(a.tasks) == 0 {
				ui.Text(c, "暂无已派发子任务。主 Agent 调用 cathulhu-cli spawn 或在上方手动派发后将在此实时显示。").FontSize(12).TextColor(t.TextMuted)
			}
			for _, tk := range a.tasks {
				tk := tk
				card := ui.Column(c.Key("tk-"+tk.ID)).Padding(10, 12).Radius(10).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(5).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						statusDot(c, p.statusColor(tk.Status))
						ui.Text(c, tk.ID).FontSize(12).Bold().Grow(1)
						tierCol := p.tierColor(tk.Tier)
						pill(c, strings.ToUpper(tk.Tier), tierCol, tierCol.Alpha(0.16))
						pill(c, shortStatusLabel(tk.Status), p.statusColor(tk.Status), p.statusColor(tk.Status).Alpha(0.15))
					})
					ui.Text(c, tk.Spec).FontSize(12)
					if tk.Branch != "" {
						ui.Text(c, "⎇ "+tk.Branch).FontSize(11).TextColor(t.TextMuted)
					}
					if tk.Summary != "" {
						ui.Text(c, "结果: "+tk.Summary).FontSize(11).TextColor(p.okColor)
					}
				})
				if card.Clicked() && tk.WorkerSessionID != "" {
					a.activeSID = tk.WorkerSessionID
					if _, ok := a.messages[tk.WorkerSessionID]; !ok {
						a.loadJournal(tk.WorkerSessionID)
					}
				}
			}
		})
	})
}

func (a *desktopApp) mailboxInspectorTab(c *ui.Context, p palette) {
	t := p.theme
	ui.Textf(c, "Agent 间异步通信 (%d)", len(a.mails)).FontSize(11).Bold().TextColor(t.TextMuted)
	ui.Scroll(c).Grow(1).Children(func() {
		ui.Column(c).Gap(8).Children(func() {
			if len(a.mails) == 0 {
				ui.Text(c, "暂无邮箱事件（dispatch / question / reply / done）。").FontSize(12).TextColor(t.TextMuted)
			}
			for _, m := range a.mails {
				m := m
				col := p.coordColor
				switch m.Kind {
				case "question":
					col = p.warnColor
				case "done":
					col = p.okColor
				case "status":
					col = p.subtleText
				}
				ui.Column(c.Key("mail-"+m.ID)).Padding(9, 10).Radius(8).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(4).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						pill(c, strings.ToUpper(m.Kind), col, col.Alpha(0.16))
						ui.Textf(c, "%s → %s", shortSessionName(m.FromSessionID), shortSessionName(m.ToSessionID)).FontSize(11).TextColor(t.TextMuted)
					})
					ui.Text(c, m.Body).FontSize(12)
				})
			}
		})
	})
}

func (a *desktopApp) gitInspectorTab(c *ui.Context, p palette) {
	t := p.theme
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "当前会话目录变更").FontSize(11).Bold().TextColor(t.TextMuted).Grow(1)
		if ui.Button(c, "刷新").Clicked() {
			a.refreshGitSummary()
		}
	})
	ui.Scroll(c).Grow(1).Children(func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Column(c).Padding(10).Radius(8).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(4).Children(func() {
				ui.Text(c, "git status --short").FontSize(11).Bold().TextColor(t.TextMuted)
				st := a.gitStatusText
				if st == "" {
					st = "(工作区干净或非 Git 目录)"
				}
				ui.Text(c, st).Selectable().FontSize(12)
			})
			ui.Column(c).Padding(10).Radius(8).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(4).Children(func() {
				ui.Text(c, "git diff --stat").FontSize(11).Bold().TextColor(t.TextMuted)
				df := a.gitDiffText
				if df == "" {
					df = "(无未暂存差异)"
				}
				ui.Text(c, df).Selectable().FontSize(12)
			})
		})
	})
}

func (a *desktopApp) refreshGitSummary() {
	sess := a.activeSession()
	if sess == nil || sess.WorkDir == "" {
		a.gitStatusText = ""
		a.gitDiffText = ""
		return
	}
	dir := sess.WorkDir
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		st, _ := worktree.StatusShort(ctx, dir)
		df, _ := worktree.DiffStat(ctx, dir)
		if a.win != nil {
			a.win.Update(func() {
				a.gitStatusText = st
				a.gitDiffText = df
			})
		} else {
			a.gitStatusText = st
			a.gitDiffText = df
		}
	}()
}
