package main

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/sakiko999/cathulhu/internal/agent"
)

func (a *desktopApp) chatView(c *ui.Context, p palette) {
	t := p.theme
	sess := a.activeSession()

	ui.Column(c).Fill().Background(t.Background).Children(func() {
		// Session header bar
		ui.Row(c).Height(52).Padding(0, 18).Gap(10).AlignItems(ui.Center).
			Background(p.cardBg).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			if sess == nil {
				ui.Text(c, "选择一个工作区开始多 Agent 协作").FontSize(14).TextColor(t.TextMuted)
				return
			}
			statusDot(c, p.statusColor(sess.Status))
			ui.Text(c, sess.Title).FontSize(15).Bold()
			if sess.Role == "coordinator" {
				pill(c, "COORDINATOR", p.coordColor, p.coordColor.Alpha(0.16))
			} else {
				pill(c, "WORKER", p.subtleText, t.Surface)
			}
			tierCol := p.tierColor(sess.Tier)
			pill(c, strings.ToUpper(sess.Tier)+" · "+sess.Model+" · "+sess.Effort, tierCol, tierCol.Alpha(0.14))
			if sess.Branch != "" {
				pill(c, "⎇ "+sess.Branch, p.subtleText, t.Surface)
			}
			ui.Spacer(c)
			if sess.Status == "running" {
				ui.Spinner(c)
			}
			ui.Text(c, shortStatusLabel(sess.Status)).FontSize(12).TextColor(p.statusColor(sess.Status))
		})

		if sess == nil {
			a.emptyWorkspaceStage(c, p)
			return
		}

		// Message timeline or Quick-Start stage
		msgs := a.messages[sess.ID]
		if len(msgs) == 0 {
			a.emptyChatStage(c, p, sess.ID, sess.Title, sess.Role)
		} else {
			a.list.Key = func(i int) any { return msgs[i].id }
			a.list.FollowEnd = true
			a.list.FollowAnimation = &ui.Smooth
			a.md.Reveal = &markdown.Reveal{Unit: markdown.ByWord}

			ui.List(c, &a.list, len(msgs), func(i int) {
				a.renderMessage(c, p, msgs[i], sess.Tier, sess.Model)
			}).Grow(1).Padding(18, 24).Gap(16).Justify(ui.End)
		}

		// Prominent inline Approval Bar when Codex requests command execution approval
		if appr, ok := a.pendingAppr[sess.ID]; ok && appr != nil {
			ui.Column(c).Margin(0, 20, 10, 20).Padding(12, 16).Gap(10).
				Radius(10).Background(p.warnColor.Alpha(0.10)).BorderWidth(1).BorderColor(p.warnColor).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					pill(c, "需要审批", p.warnColor, p.warnColor.Alpha(0.22))
					ui.Text(c, appr.Command).FontSize(13).Bold().Grow(1)
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if appr.Reason != "" {
						ui.Text(c, appr.Reason).FontSize(12).TextColor(t.TextMuted).Grow(1)
					} else {
						ui.Spacer(c)
					}
					for _, dec := range appr.AvailableDecisions {
						dec := dec
						if dec == "accept" {
							if ui.PrimaryButton(c, "允许执行").Clicked() {
								a.answerApproval(sess.ID, appr.RequestID, dec)
							}
						} else {
							label := dec
							if dec == "decline" {
								label = "拒绝"
							} else if dec == "cancel" {
								label = "取消"
							}
							if ui.Button(c, label).Clicked() {
								a.answerApproval(sess.ID, appr.RequestID, dec)
							}
						}
					}
				})
			})
		}

		// Modern Multi-Line Composer Card
		streaming := len(msgs) > 0 && msgs[len(msgs)-1].role == "assistant" && !msgs[len(msgs)-1].done
		ui.Column(c).Margin(0, 20, 16, 20).Padding(12, 14).Gap(10).Radius(12).
			Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Children(func() {
			ui.TextArea(c, &a.chatInput).Placeholder("向 " + sess.Title + " 发送指令（可直接要求主 Agent 拆解任务并派发 flash/smart 助手）...").Height(76)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Textf(c, "%s · %s · effort=%s", sess.Provider, sess.Model, sess.Effort).FontSize(11).TextColor(t.TextMuted)
				if sess.Role == "coordinator" {
					if ui.Button(c, "+ 派发助手").Clicked() {
						a.showInspector = true
						a.inspectorTab = 0
					}
				}
				ui.Spacer(c)
				if streaming {
					if ui.Button(c, "停止生成").Clicked() {
						sid := sess.ID
						go func() { _ = a.rt.InterruptSession(context.Background(), sid) }()
					}
				} else {
					canSend := strings.TrimSpace(a.chatInput) != ""
					if ui.PrimaryButton(c, "发送").Disabled(!canSend).Clicked() && canSend {
						a.submitPrompt(sess.ID, strings.TrimSpace(a.chatInput))
						a.chatInput = ""
					}
				}
			})
		})
	})
}

func (a *desktopApp) renderMessage(c *ui.Context, p palette, m *chatMessage, tier, model string) {
	t := p.theme
	switch m.role {
	case "user":
		ui.Row(c).Children(func() {
			ui.Spacer(c)
			ui.Column(c).MaxWidth(620).Padding(10, 14).Radius(12).
				Background(p.activeRowBg).BorderWidth(1).BorderColor(t.Accent.Alpha(0.35)).Gap(4).Children(func() {
				ui.Text(c, m.text).Selectable().FontSize(14)
			})
		})
	case "system":
		ui.Row(c).Padding(8, 12).Radius(8).Background(p.errColor.Alpha(0.12)).BorderWidth(1).BorderColor(p.errColor.Alpha(0.4)).Children(func() {
			ui.Text(c, m.text).FontSize(12).TextColor(p.errColor)
		})
	default:
		ui.Column(c).MaxWidth(820).Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Codex").FontSize(12).Bold()
				tierCol := p.tierColor(tier)
				pill(c, strings.ToUpper(tier), tierCol, tierCol.Alpha(0.14))
				ui.Text(c, model).FontSize(11).TextColor(t.TextMuted)
				if !m.done {
					ui.Spinner(c)
				}
			})

			if m.reasoning != "" {
				ui.Collapsible(c, "思考过程", &m.showReason, func() {
					ui.Column(c).Padding(8, 10).Radius(8).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Children(func() {
						ui.Text(c, m.reasoning).Selectable().FontSize(12).TextColor(t.TextMuted)
					})
				})
			}

			if m.toolLog != "" {
				ui.Collapsible(c, "工具执行输出", &m.showTools, func() {
					ui.Column(c).Padding(8, 10).Radius(8).Background(p.inputBg).BorderWidth(1).BorderColor(t.Border).Children(func() {
						ui.Text(c, m.toolLog).Selectable().FontSize(12).TextColor(t.TextMuted)
					})
				})
			}

			if m.text != "" {
				if m.done {
					markdown.View(c, m.text, &a.md)
				} else {
					markdown.Stream(c, m.text, &a.md)
				}
			}
		})
	}
}

func (a *desktopApp) emptyWorkspaceStage(c *ui.Context, p palette) {
	t := p.theme
	ui.Column(c).Grow(1).Center().Padding(32).Gap(16).Children(func() {
		ui.Column(c).MaxWidth(520).Padding(28).Radius(14).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(12).Children(func() {
			pill(c, "CATHULHU WORKSPACE", t.Accent, t.Accent.Alpha(0.15))
			ui.Text(c, "打开一个项目，启动你的 Codex 多 Agent 工作流").FontSize(20).Bold()
			ui.Text(c, "主 Agent 负责拆解与调度，按需派发 smart / flash 辅助 Agent 在独立 Git Worktree 并行执行，你也可以随时切进任意助手对话。").FontSize(13).TextColor(t.TextMuted)
			ui.Row(c).Gap(10).Children(func() {
				if ui.PrimaryButton(c, "+ 选择本地项目目录").Clicked() {
					a.openWorkspacePicker()
				}
				if ui.Button(c, "配置 Smart / Flash 档位").Clicked() {
					a.showTiersModal = true
				}
			})
		})
	})
}

func (a *desktopApp) emptyChatStage(c *ui.Context, p palette, sessionID, title, role string) {
	t := p.theme
	prompts := []string{
		"先扫描当前仓库的目录结构与核心模块，给出架构概览。",
		"将这个功能拆分成 2 个子任务，分别派发给 flash 助手在独立 worktree 并行实现并汇总结果。",
		"检查当前未提交的代码改动，指出潜在边界 Bug 并给出修复建议。",
	}
	ui.Column(c).Grow(1).Center().Padding(24).Gap(14).Children(func() {
		ui.Column(c).MaxWidth(640).Gap(12).Children(func() {
			ui.Textf(c, "准备就绪 · %s", title).FontSize(18).Bold()
			if role == "coordinator" {
				ui.Text(c, "这是当前工作区的主调度 Agent。直接描述目标，或点击下方快捷指令开始：").FontSize(13).TextColor(t.TextMuted)
			} else {
				ui.Text(c, "这是一个辅助 Agent 会话。你可以直接在此与它对话或查看它的执行进度。").FontSize(13).TextColor(t.TextMuted)
			}
			for i, pr := range prompts {
				pr := pr
				card := ui.Row(c.Key(i)).Padding(10, 14).Radius(10).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).AlignItems(ui.Center).Children(func() {
					ui.Text(c, pr).FontSize(13).Grow(1)
					ui.Text(c, "↗").TextColor(t.TextMuted)
				})
				if card.Clicked() {
					a.submitPrompt(sessionID, pr)
				}
			}
		})
	})
}

func (a *desktopApp) submitPrompt(sessionID, text string) {
	a.nextMsg++
	a.messages[sessionID] = append(a.messages[sessionID], &chatMessage{
		id:   a.nextMsg,
		role: "user",
		text: text,
		done: true,
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if err := a.rt.SendUserMessage(ctx, sessionID, text); err != nil {
			a.handleEvent(agent.Event{SessionID: sessionID, Kind: agent.EventError, Text: err.Error()})
		}
	}()
}

func (a *desktopApp) answerApproval(sessionID, reqID, decision string) {
	delete(a.pendingAppr, sessionID)
	go func() {
		_ = a.rt.RespondApproval(context.Background(), sessionID, reqID, decision)
	}()
}
