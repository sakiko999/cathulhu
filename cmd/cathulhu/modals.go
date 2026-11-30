package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

func (a *desktopApp) modalsView(c *ui.Context, p palette) {
	t := p.theme

	// 1. Smart / Flash Tier Settings Modal
	ui.Modal(c, &a.showTiersModal, func() {
		ui.Column(c).Width(460).Padding(20).Radius(12).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Smart / Flash 档位配置").FontSize(16).Bold().Grow(1)
				if ui.Button(c, "关闭").Clicked() {
					a.showTiersModal = false
				}
			})
			ui.Text(c, "自定义两档辅助与调度模型。未来接入 Claude Code / ACP 时可直接修改 provider。").FontSize(12).TextColor(t.TextMuted)

			ui.Divider(c)

			// Smart tier
			ui.Column(c).Gap(6).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					pill(c, "SMART", p.smartColor, p.smartColor.Alpha(0.18))
					ui.Text(c, "高推理强度 / 主调度与复杂编码").FontSize(12).TextColor(t.TextMuted)
				})
				ui.Field(c, "Model", func() {
					ui.TextInput(c, &a.smartModel).Placeholder("e.g. gpt-5.3-codex")
				})
				ui.Field(c, "Effort", func() {
					ui.Segmented(c, &a.smartEffortIdx, "low", "medium", "high").Label("Smart Effort")
				})
			})

			ui.Divider(c)

			// Flash tier
			ui.Column(c).Gap(6).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					pill(c, "FLASH", p.flashColor, p.flashColor.Alpha(0.18))
					ui.Text(c, "高速度 / 并行单测、检索与轻量修改").FontSize(12).TextColor(t.TextMuted)
				})
				ui.Field(c, "Model", func() {
					ui.TextInput(c, &a.flashModel).Placeholder("e.g. gpt-5.3-codex-mini")
				})
				ui.Field(c, "Effort", func() {
					ui.Segmented(c, &a.flashEffortIdx, "low", "medium", "high").Label("Flash Effort")
				})
			})

			ui.Row(c).Gap(8).Children(func() {
				ui.Spacer(c)
				if ui.Button(c, "取消").Clicked() {
					a.showTiersModal = false
				}
				if ui.PrimaryButton(c, "保存配置").Clicked() {
					a.saveTierConfig()
					a.showTiersModal = false
				}
			})
		})
	})

	// 2. Manual Path Add Workspace Modal (fallback to native folder picker)
	ui.Modal(c, &a.showAddWSModal, func() {
		ui.Column(c).Width(440).Padding(20).Radius(12).Background(p.cardBg).BorderWidth(1).BorderColor(t.Border).Gap(12).Children(func() {
			ui.Text(c, "通过路径添加工作区").FontSize(16).Bold()
			in := ui.TextInput(c, &a.newWSPath).Placeholder(`例如 C:\Users\you\projects\my-app`).AutoFocus()
			ui.Row(c).Gap(8).Children(func() {
				ui.Spacer(c)
				if ui.Button(c, "取消").Clicked() {
					a.showAddWSModal = false
				}
				canAdd := strings.TrimSpace(a.newWSPath) != ""
				if (ui.PrimaryButton(c, "添加").Disabled(!canAdd).Clicked() || in.Submitted()) && canAdd {
					path := strings.TrimSpace(a.newWSPath)
					a.newWSPath = ""
					a.showAddWSModal = false
					a.addWorkspaceByPath(path)
				}
			})
		})
	})
}

func effortIdxToStr(idx int) string {
	switch idx {
	case 0:
		return "low"
	case 1:
		return "medium"
	default:
		return "high"
	}
}

func effortStrToIdx(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low":
		return 0
	case "medium":
		return 1
	default:
		return 2
	}
}

func (a *desktopApp) saveTierConfig() {
	cfg := a.rt.Config()
	st := cfg.Tiers["smart"]
	st.Model = strings.TrimSpace(a.smartModel)
	st.Effort = effortIdxToStr(a.smartEffortIdx)
	cfg.Tiers["smart"] = st

	fl := cfg.Tiers["flash"]
	fl.Model = strings.TrimSpace(a.flashModel)
	fl.Effort = effortIdxToStr(a.flashEffortIdx)
	cfg.Tiers["flash"] = fl

	if err := a.rt.UpdateConfig(cfg); err != nil {
		a.statusMsg = "保存失败: " + err.Error()
	} else {
		a.statusMsg = "已保存 smart / flash 档位配置"
	}
}
