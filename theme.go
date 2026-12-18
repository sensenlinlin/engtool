package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// ---------------------------------------------------------------------------
// Design tokens. One place for the palette and metrics of the custom chrome
// so every page stays consistent.

var (
	colBg         = ui.Hex("#edf1f6")
	colCard       = ui.Hex("#ffffff")
	colField      = ui.Hex("#f7f9fc")
	colBorder     = ui.Hex("#e3e8f0")
	colBorderSoft = ui.Hex("#edf1f6")
	colInk        = ui.Hex("#0f172a")
	colInkSoft    = ui.Hex("#334155")
	colMuted      = ui.Hex("#64748b")
	colFaint      = ui.Hex("#94a3b8")
	colAccent     = ui.Hex("#2f6bff")
	colAccentDeep = ui.Hex("#1d4ed8")
	colCyan       = ui.Hex("#22d3ee")
	colGreenDeep  = ui.Hex("#15803d")
	colAmberDeep  = ui.Hex("#b45309")
	colRedDeep    = ui.Hex("#b91c1c")

	colConsoleBg     = ui.Hex("#0b1220")
	colConsoleBorder = ui.Hex("#1e293b")
	colConsoleLine   = ui.Hex("#d7e0ef")
	colConsoleMuted  = ui.Hex("#7d8ea8")

	colSideTop    = ui.Hex("#0e1729")
	colSideBottom = ui.Hex("#0a1120")
	colSideText   = ui.Hex("#c9d5e6")
	colSideIcon   = ui.Hex("#8194b0")
	colSideMuted  = ui.Hex("#6b7d9c")
	colSideLine   = ui.RGBA(255, 255, 255, 0.08)
)

// appTheme is the light workbench theme: a cool gray canvas, white panels,
// lightly tinted fields and a blue accent, with rounder corners than the
// stock light theme. Call it at the top of the root view; MyGo resets the
// frame's theme before each build.
func appTheme() *ui.Theme {
	t := *ui.LightTheme()
	t.Background = colBg
	t.Surface = colField
	t.SurfaceHover = ui.Hex("#eef2f8")
	t.SurfacePressed = ui.Hex("#e2e8f0")
	t.Border = ui.Hex("#cbd5e1")
	t.Text = colInk
	t.TextMuted = colMuted
	t.Accent = colAccent
	t.AccentHover = ui.Hex("#255de6")
	t.AccentPressed = ui.Hex("#1e4fd0")
	t.AccentText = ui.Hex("#ffffff")
	t.Danger = ui.Hex("#dc2626")
	t.Warning = ui.Hex("#d97706")
	t.Success = ui.Hex("#16a34a")
	t.Selection = ui.RGBA(47, 107, 255, 0.22)
	t.Focus = ui.RGBA(47, 107, 255, 0.45)
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = 14
	return &t
}

// cardShadow lifts white panels off the canvas with a hairline contact
// shadow and a soft ambient one below.
func cardShadow(e ui.Element) ui.Element {
	return e.Shadow(0, 1, 2, 0, ui.RGBA(15, 23, 42, 0.05)).
		Shadow(0, 10, 22, -12, ui.RGBA(15, 23, 42, 0.18))
}

// ---------------------------------------------------------------------------
// Status pills and readouts

type statusKind int

const (
	stIdle statusKind = iota
	stOk
	stInfo
	stWarn
	stErr
)

func pillColors(kind statusKind) (bg, fg, dot ui.Color) {
	switch kind {
	case stOk:
		return ui.RGBA(22, 163, 74, 0.11), colGreenDeep, ui.Hex("#22c55e")
	case stInfo:
		return ui.RGBA(47, 107, 255, 0.10), colAccentDeep, colAccent
	case stWarn:
		return ui.RGBA(217, 119, 6, 0.13), colAmberDeep, ui.Hex("#f59e0b")
	case stErr:
		return ui.RGBA(220, 38, 38, 0.10), colRedDeep, ui.Hex("#ef4444")
	default:
		return ui.RGBA(100, 116, 139, 0.12), ui.Hex("#475569"), colFaint
	}
}

// pill shows a state with a coloured dot on a soft tinted capsule.
func pill(c *ui.Context, kind statusKind, text string) {
	bg, fg, dot := pillColors(kind)
	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(3, 10).Radius(999).Background(bg).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dot)
		ui.Text(c, text).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
	})
}

// readout shows a short test result (ping, telnet) on a tinted box.
func readout(c *ui.Context, ic *ui.SVG, text string, kind statusKind) {
	bg, fg, _ := pillColors(kind)
	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(5, 10).Radius(8).Background(bg).Children(func() {
		if ic != nil {
			ui.Icon(c, ic).Size(14, 14).TextColor(fg)
		}
		ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(fg)
	})
}

// chip is a neutral count or tag capsule.
func chip(c *ui.Context, text string) {
	ui.Row(c).Padding(2, 8).Radius(999).Background(ui.Hex("#eef2f7")).Children(func() {
		ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(colInkSoft).SingleLine()
	})
}

// ---------------------------------------------------------------------------
// Cards, panels, section headers

// card builds a white panel that holds a form.
func card(c *ui.Context, fn func()) {
	cardShadow(ui.Column(c).FillWidth().Padding(12).Gap(8).Radius(12).
		Background(colCard).Border(1, colBorder)).Children(fn)
}

// cardHead is the caption row at the top of a form card.
func cardHead(c *ui.Context, ic *ui.SVG, title string) {
	ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
		if ic != nil {
			ui.Icon(c, ic).FontSize(15).TextColor(colAccent)
		}
		ui.Text(c, title).FontSize(13.5).FontWeight(600).TextColor(colInk)
	})
}

// panel builds a growing white panel with a header, a hairline and a body.
// right, when given, is laid out at the trailing edge of the header.
func panel(c *ui.Context, ic *ui.SVG, title string, right func(), fn func()) {
	panelGrow(c, 1, ic, title, right, fn)
}

// panelGrow is panel with a flex-grow weight for pages that split the
// remaining height between panels of different importance.
func panelGrow(c *ui.Context, grow float32, ic *ui.SVG, title string, right func(), fn func()) {
	cardShadow(ui.Column(c).Grow(grow).FillWidth().Radius(12).
		Background(colCard).Border(1, colBorder)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(10, 14, 8, 14).Children(func() {
			if ic != nil {
				ui.Icon(c, ic).FontSize(15).TextColor(colAccent)
			}
			ui.Text(c, title).FontSize(13.5).FontWeight(600).TextColor(colInk).SingleLine()
			if right != nil {
				ui.Spacer(c)
				right()
			}
		})
		ui.Divider(c).Background(colBorderSoft)
		ui.Column(c).Grow(1).FillWidth().Padding(10, 14, 12, 14).Gap(8).Children(fn)
	})
}

// note is a muted single line of help text led by a small icon.
func note(c *ui.Context, ic *ui.SVG, text string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
		if ic != nil {
			ui.Icon(c, ic).Size(13, 13).TextColor(colFaint)
		}
		ui.Text(c, text).FontSize(12).TextColor(colMuted).Grow(1)
	})
}

// emptyState centres an icon, a title and an explanation in a list area.
func emptyState(c *ui.Context, ic *ui.SVG, title, desc string) {
	ui.Column(c).Grow(1).FillWidth().Center().AlignItems(ui.Center).Gap(5).Padding(10, 24).Children(func() {
		ui.Row(c).Center().Size(36, 36).Radius(11).Background(colField).Border(1, colBorderSoft).Children(func() {
			ui.Icon(c, ic).Size(17, 17).TextColor(colFaint)
		})
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(colInkSoft)
		ui.Text(c, desc).FontSize(12).TextColor(colMuted).TextAlign(ui.Center).MaxWidth(460)
	})
}

// tableHead is the tinted caption row above tabular lists.
func tableHead(c *ui.Context, fn func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(6, 10).Radius(6).Background(colField).Children(fn)
}

// th styles one caption cell of a table head.
func th(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(11.5).FontWeight(600).TextColor(colMuted).SingleLine()
}

// ---------------------------------------------------------------------------
// Console

// console is the dark scrolling log area inside a panel.
func console(c *ui.Context, lines []string, st *ui.ListState, empty string) {
	ui.Column(c).Grow(1).FillWidth().Radius(9).Background(colConsoleBg).
		Border(1, colConsoleBorder).Padding(8, 10).Children(func() {
		ui.List(c, st, len(lines), func(i int) {
			ui.Text(c, strings.TrimRight(lines[i], "\n")).Font("monospace").FontSize(12).
				TextColor(colConsoleLine).Selectable().Padding(1, 2)
		}).Grow(1).FillWidth().Children(func() {
			if len(lines) == 0 {
				ui.Text(c, empty).FontSize(12).TextColor(colConsoleMuted).Padding(2, 4)
			}
		})
	})
}

// consolePanel wraps a console in a titled white panel with a line counter.
func consolePanel(c *ui.Context, ic *ui.SVG, title string, lines []string, st *ui.ListState, empty string) {
	panel(c, ic, title, func() {
		chip(c, fmt.Sprintf("%d 条", len(lines)))
	}, func() {
		console(c, lines, st, empty)
	})
}

// ---------------------------------------------------------------------------
// Buttons

// btn is a secondary button with an optional leading icon.
func btn(c *ui.Context, ic *ui.SVG, label string) ui.Element {
	b := ui.Button(c, "")
	b.Children(func() {
		if ic != nil {
			ui.Icon(c, ic).Size(15, 15)
		}
		ui.Text(c, label).FontSize(13).FontWeight(500).SingleLine()
	})
	return b
}

// primaryBtn is an accent button with an optional leading icon.
func primaryBtn(c *ui.Context, ic *ui.SVG, label string) ui.Element {
	b := ui.PrimaryButton(c, "")
	b.Children(func() {
		if ic != nil {
			ui.Icon(c, ic).Size(15, 15)
		}
		ui.Text(c, label).FontSize(13).FontWeight(600).SingleLine()
	})
	return b
}
