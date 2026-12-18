package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/session"
)

const maxLogRunes = 420

// truncateLine keeps one log row short enough that MyGo lays it out fast.
// The recorded files always hold the complete entry.
func truncateLine(s string) string {
	r := []rune(s)
	if len(r) <= maxLogRunes {
		return s
	}
	return string(r[:maxLogRunes]) + " …"
}

// card builds a bordered panel on the theme's surface.
func card(c *ui.Context, fn func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Padding(10).Gap(8).Radius(10).Background(t.Surface).Border(1, t.Border).Children(fn)
}

// hint is small secondary text.
func hint(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(12).TextColor(c.Theme().TextMuted)
}

func pageTitle(c *ui.Context, title, subtitle string) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(18).Bold()
		if subtitle != "" {
			hint(c, subtitle)
		}
	})
}

// labeled puts a small caption above a control. MyGo's own Label is the
// accessible name and is not painted, so form rows use this for visible
// captions.
func labeled(c *ui.Context, caption string, fn func()) {
	ui.Column(c).Gap(2).AlignItems(ui.Start).Children(func() {
		ui.Text(c, caption).FontSize(11).TextColor(c.Theme().TextMuted)
		fn()
	})
}

// action aligns a bare button or checkbox with the labeled inputs around
// it. Labeled inputs have a small caption above the control, so controls
// without a caption reserve the same caption line and a control-height
// box; otherwise they ride higher than their neighbours.
func action(c *ui.Context, fn func()) {
	ui.Column(c).Gap(2).AlignItems(ui.Start).Children(func() {
		ui.Text(c, " ").FontSize(11)
		ui.Row(c).AlignItems(ui.Center).MinHeight(28).Children(fn)
	})
}

// logPanel shows monospaced, selectable log rows in a growing panel.
func logPanel(c *ui.Context, lines []string, st *ui.ListState, emptyHint string) {
	t := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Padding(8).Radius(10).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.List(c, st, len(lines), func(i int) {
			ui.Text(c, lines[i]).Font("monospace").FontSize(12).Selectable().Padding(0, 2)
		}).Grow(1).FillWidth().Children(func() {
			if len(lines) == 0 {
				ui.Text(c, emptyHint).TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
	})
}

// termLog caches the rendered rows of a log so a frame only formats when
// the revision or the display mode changes.
type termLog struct {
	valid bool
	rev   int64
	mode  session.DisplayMode
	lines []string
}

func (l *termLog) invalidate() {
	l.valid = false
}

// refresh returns the rows to show, re-rendering only when needed.
func (l *termLog) refresh(rev int64, mode session.DisplayMode, snap func() []session.Entry) []string {
	if l.valid && l.rev == rev && l.mode == mode {
		return l.lines
	}
	l.valid = true
	l.rev = rev
	l.mode = mode
	l.lines = l.lines[:0]
	for _, e := range snap() {
		l.lines = append(l.lines, truncateLine(session.FormatEntry(e, mode)))
	}
	return l.lines
}

func recordDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "EngTool", "recordings")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func newRecordBase(prefix string) string {
	return filepath.Join(recordDir(), fmt.Sprintf("%s-%s", prefix, time.Now().Format("20060102-150405")))
}

func itoa(v int) string { return fmt.Sprintf("%d", v) }
