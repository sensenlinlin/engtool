package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/proto/iec104"
)

// ---------------------------------------------------------------------------
// IEC104 master

type iecMasterPage struct {
	app *App

	addr   string
	ca     string
	cmdIOA string
	cmdOn  bool
	dialing bool

	mu       sync.Mutex
	master   *iec104.Master
	logs     []string
	lastErr  string
	logState ui.ListState
	ptState  ui.ListState
}

func newIECMasterPage(a *App) *iecMasterPage {
	p := &iecMasterPage{app: a, addr: "127.0.0.1:2404", ca: "1", cmdIOA: "1", cmdOn: true}
	p.logState.FollowEnd = true
	return p
}

func (p *iecMasterPage) logLine(dir, text string) {
	p.mu.Lock()
	pushLog(&p.logs, dir+"  "+text, 500)
	p.mu.Unlock()
	p.app.touch()
}

func (p *iecMasterPage) current() *iec104.Master {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.master
}

func (p *iecMasterPage) setErr(msg string) {
	p.mu.Lock()
	p.lastErr = msg
	p.mu.Unlock()
	p.app.touch()
}

func (p *iecMasterPage) parseCA() (uint16, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(p.ca), 10, 16)
	if err != nil {
		return 0, fmt.Errorf("公共地址 CA 须为 0~65535")
	}
	return uint16(v), nil
}

func (p *iecMasterPage) connect(a *App) {
	addr := strings.TrimSpace(p.addr)
	if !strings.Contains(addr, ":") {
		p.setErr("目标地址须为 host:port，例如 127.0.0.1:2404")
		return
	}
	p.setErr("")
	p.mu.Lock()
	if p.dialing || p.master != nil {
		p.mu.Unlock()
		return
	}
	p.dialing = true
	p.mu.Unlock()
	go func() {
		defer func() {
			p.mu.Lock()
			p.dialing = false
			p.mu.Unlock()
			a.touch()
		}()
		m, err := iec104.Dial(addr, 3*time.Second)
		if err != nil {
			p.setErr(err.Error())
			p.logLine("ERR", err.Error())
			return
		}
		m.OnLog = func(dir, text string) { p.logLine(dir, text) }
		m.OnState = func(online bool, reason string) {
			p.logLine("SYS", reason)
			p.mu.Lock()
			if p.master == m {
				p.master = nil
			}
			p.mu.Unlock()
			a.touch()
		}
		if err := m.Start(); err != nil {
			_ = m.Close()
			p.setErr(err.Error())
			p.logLine("ERR", err.Error())
			return
		}
		p.mu.Lock()
		old := p.master
		p.master = m
		p.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		p.logLine("SYS", "已连接并完成 STARTDT: "+addr)
	}()
}

func (p *iecMasterPage) disconnect(a *App) {
	if m := p.current(); m != nil {
		_ = m.Close()
	}
	p.setErr("")
}

func (p *iecMasterPage) interrogate(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	ca, err := p.parseCA()
	if err != nil {
		p.setErr(err.Error())
		return
	}
	if err := m.Interrogation(ca); err != nil {
		p.setErr(err.Error())
	}
}

func (p *iecMasterPage) testFrame(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	if err := m.SendTestFrame(); err != nil {
		p.setErr(err.Error())
	}
}

func (p *iecMasterPage) command(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	ca, err := p.parseCA()
	if err != nil {
		p.setErr(err.Error())
		return
	}
	ioa64, err := strconv.ParseUint(strings.TrimSpace(p.cmdIOA), 10, 24)
	if err != nil {
		p.setErr("遥控 IOA 须为 0~16777215 的整数")
		return
	}
	if err := m.SingleCommand(uint32(ioa64), ca, p.cmdOn); err != nil {
		p.setErr(err.Error())
	}
}

func (p *iecMasterPage) view(c *ui.Context, a *App) {
	t := c.Theme()
	pageTitle(c, "IEC104 主站", "IEC 60870-5-104 控制站：STARTDT、总召唤、单点遥控、TESTFR，解析遥信/遥测")

	m := p.current()
	p.mu.Lock()
	lastErr := p.lastErr
	dialing := p.dialing
	p.mu.Unlock()

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.addr).Label("从站地址").Placeholder("127.0.0.1:2404").Width(190)
			ui.TextInput(c, &p.ca).Label("公共地址 CA").Width(80)
			if m != nil {
				if ui.Button(c, "断开").Clicked() {
					p.disconnect(a)
				}
			} else if ui.PrimaryButton(c, "连接").Clicked() {
				p.connect(a)
			}
			if m != nil {
				if ui.PrimaryButton(c, "总召唤").Clicked() {
					p.interrogate(a)
				}
				if ui.Button(c, "测试帧 TESTFR").Clicked() {
					p.testFrame(a)
				}
				ui.Text(c, "已连接 "+m.Addr()).FontSize(13).TextColor(t.Success)
			} else if dialing {
				ui.Text(c, "连接中…").FontSize(13).TextColor(t.Warning)
			} else {
				ui.Text(c, "未连接").FontSize(13).TextColor(t.TextMuted)
			}
			if lastErr != "" {
				ui.Text(c, lastErr).FontSize(12).TextColor(t.Danger)
			}
		})
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "单点遥控 (C_SC_NA_1):").FontSize(12).TextColor(t.TextMuted)
			ui.TextInput(c, &p.cmdIOA).Label("遥信 IOA").Width(90)
			ui.Checkbox(c, &p.cmdOn, "合 (1)")
			if ui.Button(c, "发送遥控").Clicked() {
				p.command(a)
			}
			hint(c, "遥控选择位固定为 0（直接执行）；从站应在确认帧中回显并更新对应遥信点。")
		})
	})

	var pts []iec104.Point
	if m != nil {
		pts = m.Points()
	}
	p.mu.Lock()
	logs := append([]string(nil), p.logs...)
	p.mu.Unlock()

	ui.Column(c).Grow(1).FillWidth().Padding(8).Radius(10).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, fmt.Sprintf("点表（%d 个信息对象）", len(pts))).FontSize(12).Bold().Padding(0, 4, 4, 4)
		ui.Row(c).Gap(10).Padding(0, 4, 2, 4).Children(func() {
			ui.Text(c, "IOA").FontSize(12).Bold().Width(70)
			ui.Text(c, "类型").FontSize(12).Bold().Width(110)
			ui.Text(c, "值").FontSize(12).Bold().Width(120)
			ui.Text(c, "品质").FontSize(12).Bold().Width(90)
			ui.Text(c, "更新时间").FontSize(12).Bold().Grow(1)
		})
		ui.List(c, &p.ptState, len(pts), func(i int) {
			pt := pts[i]
			ui.Row(c).Gap(10).Padding(1, 4).Children(func() {
				ui.Text(c, fmt.Sprintf("%d", pt.IOA)).Font("monospace").FontSize(12).Width(70)
				ui.Text(c, fmt.Sprintf("%s (%d)", pt.KindText(), pt.TypeID)).FontSize(12).Width(110)
				ui.Text(c, pt.ValueText()).Font("monospace").FontSize(12).Width(120)
				ui.Text(c, iec104.QualityText(pt.Quality)).FontSize(12).Width(90)
				ui.Text(c, pt.At.Format("15:04:05.000")).Font("monospace").FontSize(12).Grow(1)
			})
		}).Grow(1).FillWidth().Children(func() {
			if len(pts) == 0 {
				ui.Text(c, "尚无点数据。连接后点“总召唤”，从站上送的遥信、遥测会出现在这里。").TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
		ui.Divider(c)
		ui.Text(c, "报文日志（I/S/U 帧十六进制与解析）").FontSize(12).Bold().Padding(0, 4, 4, 4)
		ui.List(c, &p.logState, len(logs), func(i int) {
			ui.Text(c, strings.TrimRight(logs[i], "\n")).Font("monospace").FontSize(12).Selectable().Padding(0, 2)
		}).Grow(1).FillWidth().Children(func() {
			if len(logs) == 0 {
				ui.Text(c, "尚无报文。").TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
	})
}

// ---------------------------------------------------------------------------
// IEC104 slave simulator

type iecSlavePage struct {
	app *App

	addr       string
	ca         string
	intervalMs string
	autoPush   bool
	lastErr    string

	mu       sync.Mutex
	slave    *iec104.Slave
	pushStop chan struct{}
	logs     []string
	logState ui.ListState
	ptState  ui.ListState
}

func newIECSlavePage(a *App) *iecSlavePage {
	p := &iecSlavePage{app: a, addr: "0.0.0.0:2404", ca: "1", intervalMs: "2000"}
	p.logState.FollowEnd = true
	return p
}

func (p *iecSlavePage) logLine(dir, text string) {
	p.mu.Lock()
	pushLog(&p.logs, dir+"  "+text, 500)
	p.mu.Unlock()
	p.app.touch()
}

func (p *iecSlavePage) current() *iec104.Slave {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.slave
}

func (p *iecSlavePage) start(a *App) {
	p.lastErr = ""
	if p.current() != nil {
		return
	}
	ca64, err := strconv.ParseUint(strings.TrimSpace(p.ca), 10, 16)
	if err != nil {
		p.lastErr = "公共地址 CA 须为 0~65535"
		return
	}
	addr := strings.TrimSpace(p.addr)
	if addr == "" {
		p.lastErr = "请填写监听地址"
		return
	}
	if !strings.Contains(addr, ":") {
		addr = ":" + addr
	}
	slave, err := iec104.Listen(iec104.SlaveOptions{
		Addr:       addr,
		CommonAddr: uint16(ca64),
		Points:     iec104.DefaultPoints(),
		OnLog:      func(dir, text string) { p.logLine(dir, text) },
	})
	if err != nil {
		p.lastErr = err.Error()
		p.logLine("ERR", err.Error())
		return
	}
	p.mu.Lock()
	p.slave = slave
	p.mu.Unlock()
	p.app.touch()
	if p.autoPush {
		p.restartPush()
	}
}

func (p *iecSlavePage) stop(a *App) {
	p.mu.Lock()
	stop := p.pushStop
	p.pushStop = nil
	slave := p.slave
	p.slave = nil
	p.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if slave != nil {
		_ = slave.Close()
		p.logLine("SYS", "从站已停止")
	}
	p.lastErr = ""
	p.app.touch()
}

func (p *iecSlavePage) restartPush() {
	p.mu.Lock()
	old := p.pushStop
	p.pushStop = nil
	slave := p.slave
	p.mu.Unlock()
	if old != nil {
		close(old)
	}
	if !p.autoPush || slave == nil {
		return
	}
	ms, err := strconv.Atoi(strings.TrimSpace(p.intervalMs))
	if err != nil || ms < 100 {
		p.autoPush = false
		p.lastErr = "上送周期须为不小于 100 的毫秒数"
		return
	}
	stop := make(chan struct{})
	p.mu.Lock()
	p.pushStop = stop
	p.mu.Unlock()
	p.logLine("SYS", fmt.Sprintf("周期上送已启动：每 %d ms 上送全部仿真点（遥测每次 +1.0）", ms))
	go func() {
		t := time.NewTicker(time.Duration(ms) * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				pts := slave.Points()
				for i := range pts {
					if pts[i].TypeID == iec104.TypeShortFloat {
						pts[i].Value = math.Round((pts[i].Value+1.0)*1000) / 1000
					}
				}
				slave.SetPoints(pts)
				slave.Broadcast()
			}
		}
	}()
}

func (p *iecSlavePage) syncPush(a *App) {
	p.lastErr = ""
	if p.slave == nil {
		p.mu.Lock()
		stop := p.pushStop
		p.pushStop = nil
		p.mu.Unlock()
		if stop != nil {
			close(stop)
		}
		return
	}
	p.restartPush()
	a.touch()
}

func (p *iecSlavePage) broadcastNow(a *App) {
	slave := p.current()
	if slave == nil {
		p.lastErr = "从站未启动"
		a.touch()
		return
	}
	n := slave.Broadcast()
	p.logLine("SYS", fmt.Sprintf("手动上送 %d 帧（仅发送给已完成 STARTDT 的主站）", n))
	a.touch()
}

func (p *iecSlavePage) view(c *ui.Context, a *App) {
	t := c.Theme()
	pageTitle(c, "IEC104 从站模拟", "被控站：应答 STARTDT/TESTFR、响应总召唤、接受单点遥控、周期或手动上送遥信与遥测")

	slave := p.current()

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.addr).Label("监听地址").Placeholder("0.0.0.0:2404").Width(180)
			ui.TextInput(c, &p.ca).Label("公共地址 CA").Width(80)
			ui.TextInput(c, &p.intervalMs).Label("上送周期 ms").Width(100)
			if ui.Checkbox(c, &p.autoPush, "周期上送（遥测 +1.0）").Changed() {
				p.syncPush(a)
			}
			if slave != nil {
				if ui.Button(c, "停止从站").Clicked() {
					p.stop(a)
				}
				if ui.PrimaryButton(c, "立即上送一次").Clicked() {
					p.broadcastNow(a)
				}
				ui.Text(c, fmt.Sprintf("运行中 %s · 主站 %d 个", slave.Addr(), slave.Connected())).FontSize(13).TextColor(t.Success)
			} else {
				if ui.PrimaryButton(c, "启动从站").Clicked() {
					p.start(a)
				}
				ui.Text(c, "未启动").FontSize(13).TextColor(t.TextMuted)
			}
			if p.lastErr != "" {
				ui.Text(c, p.lastErr).FontSize(12).TextColor(t.Danger)
			}
		})
		hint(c, "默认仿真点：遥信 IOA 1~4（1/0 交替），遥测 IOA 1001~1004（短浮点数）。主站总召时按 激活确认(7) → 响应总召(20) 各点 → 激活终止(10) 应答。")
	})

	var pts []iec104.Point
	if slave != nil {
		pts = slave.Points()
	}

	ui.Column(c).Grow(1).FillWidth().Padding(8).Radius(10).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, fmt.Sprintf("仿真点表（%d 个）", len(pts))).FontSize(12).Bold().Padding(0, 4, 4, 4)
		ui.Row(c).Gap(10).Padding(0, 4, 2, 4).Children(func() {
			ui.Text(c, "IOA").FontSize(12).Bold().Width(70)
			ui.Text(c, "类型").FontSize(12).Bold().Width(110)
			ui.Text(c, "当前值").FontSize(12).Bold().Width(120)
			ui.Text(c, "说明").FontSize(12).Bold().Grow(1)
		})
		ui.List(c, &p.ptState, len(pts), func(i int) {
			pt := pts[i]
			ui.Row(c).Gap(10).Padding(1, 4).Children(func() {
				ui.Text(c, fmt.Sprintf("%d", pt.IOA)).Font("monospace").FontSize(12).Width(70)
				ui.Text(c, fmt.Sprintf("%s (%d)", pt.KindText(), pt.TypeID)).FontSize(12).Width(110)
				ui.Text(c, pt.ValueText()).Font("monospace").FontSize(12).Width(120)
				ui.Text(c, iec104.TypeName(pt.TypeID)).FontSize(12).Grow(1)
			})
		}).Grow(1).FillWidth().Children(func() {
			if len(pts) == 0 {
				ui.Text(c, "启动从站后显示仿真点表。").TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
		ui.Divider(c)
		ui.Text(c, "报文日志（主站请求 RX / 从站上送 TX）").FontSize(12).Bold().Padding(0, 4, 4, 4)
		p.mu.Lock()
		logs := append([]string(nil), p.logs...)
		p.mu.Unlock()
		ui.List(c, &p.logState, len(logs), func(i int) {
			ui.Text(c, strings.TrimRight(logs[i], "\n")).Font("monospace").FontSize(12).Selectable().Padding(0, 2)
		}).Grow(1).FillWidth().Children(func() {
			if len(logs) == 0 {
				ui.Text(c, "尚无报文。启动从站后，主站的连接、总召、遥控报文会显示在这里。").TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
	})
}
