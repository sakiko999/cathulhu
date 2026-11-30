package main

import "github.com/egoist/mygo/ui"

type palette struct {
	theme       *ui.Theme
	railBg      ui.Color
	cardBg      ui.Color
	cardHover   ui.Color
	activeRowBg ui.Color
	inputBg     ui.Color
	subtleText  ui.Color

	smartColor  ui.Color
	flashColor  ui.Color
	coordColor  ui.Color
	okColor     ui.Color
	warnColor   ui.Color
	errColor    ui.Color
	purpleColor ui.Color
}

func cathulhuPalette(dark bool) palette {
	if !dark {
		t := ui.LightTheme()
		t.Background = ui.Hex("#F8FAFC")
		t.Surface = ui.Hex("#FFFFFF")
		t.SurfaceHover = ui.Hex("#F1F5F9")
		t.SurfacePressed = ui.Hex("#E2E8F0")
		t.Border = ui.Hex("#E2E8F0")
		t.Text = ui.Hex("#0F172A")
		t.TextMuted = ui.Hex("#64748B")
		t.Accent = ui.Hex("#0284C7")
		t.AccentHover = ui.Hex("#0369A1")
		t.AccentPressed = ui.Hex("#075985")
		t.AccentText = ui.Hex("#FFFFFF")
		return palette{
			theme:       t,
			railBg:      ui.Hex("#F1F5F9"),
			cardBg:      ui.Hex("#FFFFFF"),
			cardHover:   ui.Hex("#F8FAFC"),
			activeRowBg: ui.Hex("#E0F2FE"),
			inputBg:     ui.Hex("#FFFFFF"),
			subtleText:  ui.Hex("#64748B"),
			smartColor:  ui.Hex("#4F46E5"),
			flashColor:  ui.Hex("#0891B2"),
			coordColor:  ui.Hex("#0284C7"),
			okColor:     ui.Hex("#16A34A"),
			warnColor:   ui.Hex("#D97706"),
			errColor:    ui.Hex("#DC2626"),
			purpleColor: ui.Hex("#7C3AED"),
		}
	}

	t := ui.DarkTheme()
	t.Background = ui.Hex("#0D1117")
	t.Surface = ui.Hex("#161B22")
	t.SurfaceHover = ui.Hex("#1F2630")
	t.SurfacePressed = ui.Hex("#28313E")
	t.Border = ui.Hex("#263040")
	t.Text = ui.Hex("#E6EDF3")
	t.TextMuted = ui.Hex("#8B949E")
	t.Accent = ui.Hex("#2F81F7")
	t.AccentHover = ui.Hex("#4B94F9")
	t.AccentPressed = ui.Hex("#1F6FEB")
	t.AccentText = ui.Hex("#FFFFFF")
	return palette{
		theme:       t,
		railBg:      ui.Hex("#11161D"),
		cardBg:      ui.Hex("#161C24"),
		cardHover:   ui.Hex("#1D2530"),
		activeRowBg: ui.Hex("#1C2D42"),
		inputBg:     ui.Hex("#131922"),
		subtleText:  ui.Hex("#8B949E"),
		smartColor:  ui.Hex("#818CF8"),
		flashColor:  ui.Hex("#22D3EE"),
		coordColor:  ui.Hex("#38BDF8"),
		okColor:     ui.Hex("#3FB950"),
		warnColor:   ui.Hex("#D29922"),
		errColor:    ui.Hex("#F85149"),
		purpleColor: ui.Hex("#A371F7"),
	}
}

func (p palette) statusColor(status string) ui.Color {
	switch status {
	case "running":
		return p.okColor
	case "waiting_approval":
		return p.warnColor
	case "waiting_reply", "blocked":
		return p.purpleColor
	case "done", "completed":
		return p.flashColor
	case "error", "failed":
		return p.errColor
	default:
		return p.subtleText
	}
}

func (p palette) tierColor(tier string) ui.Color {
	if tier == "smart" {
		return p.smartColor
	}
	return p.flashColor
}

func statusDot(c *ui.Context, col ui.Color) {
	ui.Box(c).Width(8).Height(8).Radius(999).Background(col).Shrink(0)
}

func pill(c *ui.Context, label string, fg ui.Color, bg ui.Color) {
	ui.Row(c).Padding(2, 8).Radius(999).Background(bg).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(11).Bold().TextColor(fg)
	})
}
