package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *desktopApp) topBarView(c *ui.Context, p palette) {
	t := p.theme
	ui.Row(c).Height(46).Padding(0, 14).Gap(10).AlignItems(ui.Center).
		Background(p.railBg).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		// Brand title + subtle badge
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(10).Height(10).Radius(3).Background(t.Accent)
			ui.Text(c, "Cathulhu").FontSize(15).Bold()
			pill(c, "v1 · CODEX", t.Accent, t.Accent.Alpha(0.14))
		})

		ui.Divider(c)

		// Active workspace context + native folder picker button
		if ws := a.activeWorkspace(); ws != nil {
			ui.Text(c, ws.Name).FontSize(13).Bold()
			pill(c, strings.ToUpper(ws.Kind), p.subtleText, t.Surface)
		} else {
			ui.Text(c, "未选择工作区").FontSize(13).TextColor(t.TextMuted)
		}

		if ui.Button(c, "+ 打开项目").Clicked() {
			a.openWorkspacePicker()
		}

		ui.Spacer(c)

		// Live fleet metrics
		running, waiting := a.fleetCounts()
		if running > 0 {
			pill(c, statusTextf("%d 运行中", running), p.okColor, p.okColor.Alpha(0.15))
		}
		if waiting > 0 {
			pill(c, statusTextf("%d 待审批", waiting), p.warnColor, p.warnColor.Alpha(0.18))
		}

		// Controls: Tiers Modal, Theme Toggle, Inspector Toggle
		if ui.Button(c, "档位配置").Clicked() {
			a.showTiersModal = true
		}
		themeLabel := "浅色"
		if !a.darkMode {
			themeLabel = "暗色"
		}
		if ui.Button(c, themeLabel).Clicked() {
			a.darkMode = !a.darkMode
		}
		panelLabel := "隐藏面板"
		if !a.showInspector {
			panelLabel = "编排面板"
		}
		if ui.Button(c, panelLabel).Clicked() {
			a.showInspector = !a.showInspector
		}
	})
}

func (a *desktopApp) sidebarView(c *ui.Context, p palette) {
	t := p.theme
	ui.Column(c).Fill().Background(p.railBg).Padding(12).Gap(10).Children(func() {
		// Search filter
		ui.SearchField(c, &a.sidebarQuery).Placeholder("筛选工作区或 Agent...")

		// Workspaces header + quick add
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "工作区").FontSize(11).Bold().TextColor(t.TextMuted).Grow(1)
			if ui.Button(c, "路径添加").Clicked() {
				a.showAddWSModal = true
			}
		})

		query := strings.ToLower(strings.TrimSpace(a.sidebarQuery))

		// Workspaces list (compact)
		ui.Column(c).Gap(4).Children(func() {
			if len(a.workspaces) == 0 {
				ui.Column(c).Padding(10).Radius(8).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(6).Children(func() {
					ui.Text(c, "暂无工作区").FontSize(13).Bold()
					ui.Text(c, "点击顶部「+ 打开项目」选择本地 Git 仓库或文件夹。").FontSize(12).TextColor(t.TextMuted)
				})
			}
			for _, ws := range a.workspaces {
				ws := ws
				if query != "" && !strings.Contains(strings.ToLower(ws.Name), query) && !strings.Contains(strings.ToLower(ws.RootPath), query) {
					continue
				}
				selected := ws.ID == a.activeWSID
				bg := p.cardBg
				borderCol := t.Border
				if selected {
					bg = p.activeRowBg
					borderCol = t.Accent
				}
				row := ui.Row(c.Key("ws-"+ws.ID)).Padding(8, 10).Radius(8).Gap(8).AlignItems(ui.Center).
					Background(bg).BorderWidth(1).BorderColor(borderCol).Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, ws.Name).FontSize(13).Bold()
						ui.Text(c, shortenPath(ws.RootPath, 28)).FontSize(11).TextColor(t.TextMuted)
					})
					pill(c, strings.ToUpper(ws.Kind), p.subtleText, t.Surface)
				})
				if row.Clicked() {
					a.activeWSID = ws.ID
					a.activeSID = ""
					a.reloadWorkspace()
					a.refreshGitSummary()
				}
			}
		})

		ui.Divider(c)

		// Workspace Agents Fleet (equal-access switching: click any coordinator or helper)
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "工作区 AGENTS").FontSize(11).Bold().TextColor(t.TextMuted).Grow(1)
			if a.activeWSID != "" {
				if ui.Button(c, "+ 主会话").Clicked() {
					if sess, err := a.rt.CreateCoordinatorSession(context.Background(), a.activeWSID, "smart", ""); err == nil {
						a.activeSID = sess.ID
						a.reloadWorkspace()
					}
				}
			}
		})

		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(6).Children(func() {
				for _, s := range a.sessions {
					s := s
					if query != "" && !strings.Contains(strings.ToLower(s.Title), query) && !strings.Contains(strings.ToLower(s.Tier), query) {
						continue
					}
					selected := s.ID == a.activeSID
					bg := p.cardBg
					borderCol := t.Border
					if selected {
						bg = p.activeRowBg
						borderCol = t.Accent
					}
					row := ui.Column(c.Key("sess-"+s.ID)).Padding(9, 10).Radius(8).Gap(5).
						Background(bg).BorderWidth(1).BorderColor(borderCol).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							statusDot(c, p.statusColor(s.Status))
							ui.Text(c, s.Title).FontSize(13).Bold().Grow(1)
							if a.pendingAppr[s.ID] != nil {
								pill(c, "待审批", p.warnColor, p.warnColor.Alpha(0.18))
							}
						})
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							if s.Role == "coordinator" {
								pill(c, "MAIN", p.coordColor, p.coordColor.Alpha(0.16))
							} else {
								pill(c, "HELPER", p.subtleText, t.Surface)
							}
							tierCol := p.tierColor(s.Tier)
							pill(c, strings.ToUpper(s.Tier), tierCol, tierCol.Alpha(0.16))
							ui.Spacer(c)
							ui.Text(c, shortStatusLabel(s.Status)).FontSize(11).TextColor(p.statusColor(s.Status))
						})
						if s.Branch != "" {
							ui.Text(c, "⎇ "+s.Branch).FontSize(11).TextColor(t.TextMuted)
						}
					})
					if row.Clicked() {
						a.activeSID = s.ID
						if _, ok := a.messages[s.ID]; !ok {
							a.loadJournal(s.ID)
						}
						a.refreshGitSummary()
					}
				}
			})
		})

		// Footer status toast
		if a.statusMsg != "" {
			ui.Row(c).Padding(7, 9).Radius(6).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Children(func() {
				ui.Text(c, a.statusMsg).FontSize(11).TextColor(t.TextMuted).Grow(1)
			})
		}
	})
}

func (a *desktopApp) openWorkspacePicker() {
	if a.win == nil {
		a.showAddWSModal = true
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:    a.win,
			Title:     "选择项目目录（Git 仓库或普通文件夹）",
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.addWorkspaceByPath(paths[0])
	}()
}

func (a *desktopApp) addWorkspaceByPath(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	ws, err := a.rt.AddWorkspace(context.Background(), path)
	update := func() {
		if err != nil {
			a.statusMsg = "添加失败: " + err.Error()
			return
		}
		a.activeWSID = ws.ID
		if sess, sErr := a.rt.CreateCoordinatorSession(context.Background(), ws.ID, "smart", "主调度 · Smart"); sErr == nil {
			a.activeSID = sess.ID
		}
		a.reloadAll()
		a.refreshGitSummary()
		a.statusMsg = "已打开工作区: " + ws.Name
	}
	if a.win != nil {
		a.win.Update(update)
	} else {
		update()
	}
}
