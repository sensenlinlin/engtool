package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/probe"
)

// probePage is the LAN scan / ping / telnet page.
type probePage struct {
	app *App

	// form (main thread)
	cidr        string
	ports       string
	timeoutMs   string
	concurrency string
	usePing     bool
	pingHost    string
	telHost     string
	telPort     string

	// state shared with the worker goroutines, guarded by mu
	mu        sync.Mutex
	scanning  bool
	cancel    context.CancelFunc
	done      int
	total     int
	hosts     []probe.Host
	scanErr   string
	pingText  string
	telText   string
	listState ui.ListState
}

func newProbePage(a *App) *probePage {
	p := &probePage{
		app:         a,
		ports:       "22,23,80,443,502,1883,2404",
		timeoutMs:   "500",
		concurrency: "64",
		usePing:     true,
		pingHost:    "127.0.0.1",
		telHost:     "127.0.0.1",
		telPort:     "23",
		pingText:    "尚未检测",
		telText:     "尚未检测",
	}
	if cs := probe.LocalCIDRs(); len(cs) > 0 {
		p.cidr = cs[0]
	} else {
		p.cidr = "192.168.1.0/24"
	}
	return p
}

func (p *probePage) setPing(a *App, s string) {
	p.mu.Lock()
	p.pingText = s
	p.mu.Unlock()
	a.touch()
}

func (p *probePage) setTel(a *App, s string) {
	p.mu.Lock()
	p.telText = s
	p.mu.Unlock()
	a.touch()
}

func (p *probePage) startScan(a *App) {
	timeoutMs, err := strconv.Atoi(strings.TrimSpace(p.timeoutMs))
	if err != nil || timeoutMs < 50 || timeoutMs > 10000 {
		p.setScanErr(a, "超时须为 50~10000 的毫秒数")
		return
	}
	conc, err := strconv.Atoi(strings.TrimSpace(p.concurrency))
	if err != nil || conc < 1 || conc > 512 {
		p.setScanErr(a, "并发数须为 1~512")
		return
	}
	cidr := strings.TrimSpace(p.cidr)
	ports := probe.ParsePorts(p.ports)
	usePing := p.usePing
	if _, _, err := netSplitCIDR(cidr); err != nil {
		p.setScanErr(a, err.Error())
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	if p.scanning {
		p.mu.Unlock()
		cancel()
		return
	}
	p.scanning = true
	p.cancel = cancel
	p.done, p.total = 0, 0
	p.hosts = nil
	p.scanErr = ""
	p.mu.Unlock()
	a.touch()

	go func() {
		hosts, scanErr := probe.Scan(ctx, cidr, probe.ScanOptions{
			Ports:       ports,
			Timeout:     time.Duration(timeoutMs) * time.Millisecond,
			UsePing:     usePing,
			Concurrency: conc,
			MaxHosts:    1024,
			OnHost: func(h probe.Host) {
				if !h.Alive {
					return
				}
				p.mu.Lock()
				p.hosts = append(p.hosts, h)
				p.mu.Unlock()
				a.touch()
			},
			OnProgress: func(done, total int) {
				p.mu.Lock()
				p.done, p.total = done, total
				p.mu.Unlock()
				a.touch()
			},
		})
		p.mu.Lock()
		p.scanning = false
		p.cancel = nil
		if scanErr != nil {
			p.scanErr = scanErr.Error()
		} else {
			p.hosts = hosts
			p.scanErr = ""
		}
		p.mu.Unlock()
		a.touch()
	}()
}

func (p *probePage) stopScan(a *App) {
	p.mu.Lock()
	cancel := p.cancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (p *probePage) setScanErr(a *App, msg string) {
	p.mu.Lock()
	p.scanErr = msg
	p.mu.Unlock()
	a.touch()
}

func (p *probePage) doPing(a *App) {
	host := strings.TrimSpace(p.pingHost)
	if host == "" {
		p.setPing(a, "请输入目标主机")
		return
	}
	p.setPing(a, "Ping "+host+" …")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		d, err := probe.Ping(ctx, host, 1500*time.Millisecond)
		if err != nil {
			p.setPing(a, fmt.Sprintf("%s 不可达（%v）", host, err))
			return
		}
		p.setPing(a, fmt.Sprintf("%s 可达，延迟 %s", host, d.Round(10*time.Microsecond)))
	}()
}

func (p *probePage) doTelnet(a *App) {
	host := strings.TrimSpace(p.telHost)
	if host == "" {
		p.setTel(a, "请输入 Telnet 目标主机")
		return
	}
	port, err := strconv.Atoi(strings.TrimSpace(p.telPort))
	if err != nil || port < 1 || port > 65535 {
		p.setTel(a, "端口须为 1~65535")
		return
	}
	p.setTel(a, fmt.Sprintf("检测 %s:%d …", host, port))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		msg, _ := probe.Telnet(ctx, host, port, 1500*time.Millisecond)
		p.setTel(a, msg)
	}()
}

func (p *probePage) view(c *ui.Context, a *App) {
	pageTitle(c, "网络探测", "局域网扫描、ping 延迟、telnet 端口连通性")

	p.mu.Lock()
	scanning, done, total, n, scanErr := p.scanning, p.done, p.total, len(p.hosts), p.scanErr
	pingText, telText := p.pingText, p.telText
	p.mu.Unlock()

	card(c, func() {
		cardHead(c, iconScan, "网段扫描")
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "网段 (CIDR)", func() { ui.TextInput(c, &p.cidr).Placeholder("192.168.1.0/24").Width(180) })
			labeled(c, "探测端口（逗号 / 范围）", func() { ui.TextInput(c, &p.ports).Placeholder("22,23,80,443,502").Width(230) })
			labeled(c, "超时 ms", func() { ui.TextInput(c, &p.timeoutMs).Width(84) })
			labeled(c, "并发", func() { ui.TextInput(c, &p.concurrency).Width(70) })
			action(c, func() { ui.Checkbox(c, &p.usePing, "ICMP ping") })
			action(c, func() {
				if btn(c, iconWifi, "填入本机网段").Clicked() {
					if cs := probe.LocalCIDRs(); len(cs) > 0 {
						p.cidr = cs[0]
					}
				}
			})
			action(c, func() {
				if scanning {
					if btn(c, iconStop, "停止扫描").Clicked() {
						p.stopScan(a)
					}
				} else if primaryBtn(c, iconSearch, "开始扫描").Clicked() {
					p.startScan(a)
				}
			})
		})
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			switch {
			case scanErr != "":
				pill(c, stErr, "参数错误")
				ui.Text(c, scanErr).FontSize(12).TextColor(colRedDeep)
			case scanning:
				pill(c, stInfo, "扫描中")
				ui.Text(c, fmt.Sprintf("已完成 %d / %d，发现 %d 台主机", done, total, n)).FontSize(12).TextColor(colInkSoft)
			case n > 0 || total > 0:
				pill(c, stOk, "扫描完成")
				ui.Text(c, fmt.Sprintf("共 %d 个地址，发现 %d 台主机（ping 或端口可达）", total, n)).FontSize(12).TextColor(colInkSoft)
			default:
				ui.Icon(c, iconInfo).Size(13, 13).TextColor(colFaint)
				ui.Text(c, "主机存活判定：ICMP ping 有回应，或任一探测端口 TCP 可连接。").FontSize(12).TextColor(colMuted)
			}
		})
	})

	card(c, func() {
		cardHead(c, iconActivity, "Ping / Telnet 连通性")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "Ping 目标", func() { ui.TextInput(c, &p.pingHost).Width(140) })
			action(c, func() {
				if btn(c, iconActivity, "Ping").Clicked() {
					p.doPing(a)
				}
			})
			action(c, func() { readout(c, iconWifi, pingText, probeKind(pingText)) })

			ui.Divider(c).Height(30).Background(colBorder)

			labeled(c, "Telnet 主机", func() { ui.TextInput(c, &p.telHost).Width(140) })
			labeled(c, "端口", func() { ui.TextInput(c, &p.telPort).Width(70) })
			action(c, func() {
				if btn(c, iconPlug, "Telnet 检测").Clicked() {
					p.doTelnet(a)
				}
			})
			action(c, func() { readout(c, iconInfo, telText, probeKind(telText)) })
		})
	})

	p.mu.Lock()
	hosts := append([]probe.Host(nil), p.hosts...)
	p.mu.Unlock()

	panel(c, iconLayers, "扫描结果", func() {
		chip(c, fmt.Sprintf("%d 台主机", len(hosts)))
	}, func() {
		tableHead(c, func() {
			th(c, "IP 地址").Width(136)
			th(c, "延迟").Width(82)
			th(c, "主机名").Width(156)
			th(c, "开放端口").Grow(1)
		})
		if len(hosts) == 0 {
			emptyState(c, iconScan, "尚无扫描结果", "填写网段与要探测的端口（如 23 用于 telnet、502 用于 Modbus、1883 用于 MQTT、2404 用于 IEC104），点“开始扫描”。")
			return
		}
		ui.List(c, &p.listState, len(hosts), func(i int) {
			h := hosts[i]
			row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(7, 10).Radius(6)
			row.Children(func() {
				ui.Text(c, h.IP).Font("monospace").FontSize(12.5).FontWeight(600).TextColor(colInk).Width(136).Selectable()
				latencyCell(c, h.Latency)
				if h.Hostname == "" {
					ui.Text(c, "—").FontSize(12.5).TextColor(colFaint).Width(156)
				} else {
					ui.Text(c, h.Hostname).FontSize(12.5).TextColor(colInkSoft).Width(156).SingleLine()
				}
				portsCell(c, h.OpenPorts)
			})
			if row.Hovered() {
				row.Background(colField)
			}
		}).Grow(1).FillWidth()
	})
}

// latencyCell shows the round-trip time, green for snappy and amber for slow.
func latencyCell(c *ui.Context, d time.Duration) {
	ui.Row(c).Width(82).AlignItems(ui.Center).Children(func() {
		if d <= 0 {
			ui.Text(c, "—").FontSize(12.5).TextColor(colFaint)
			return
		}
		col := colGreenDeep
		if d >= 50*time.Millisecond {
			col = colAmberDeep
		}
		ui.Text(c, latencyText(d)).FontSize(12.5).FontWeight(600).TextColor(col).FontFeatures("tnum")
	})
}

// portsCell shows open ports as compact accent chips.
func portsCell(c *ui.Context, ports []int) {
	ui.Row(c).Grow(1).Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
		if len(ports) == 0 {
			ui.Text(c, "仅 ping 可达").FontSize(12).TextColor(colFaint)
			return
		}
		for _, port := range ports {
			ui.Row(c).Padding(1, 6).Radius(4).Background(ui.Hex("#eaf1ff")).Children(func() {
				ui.Text(c, strconv.Itoa(port)).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(colAccentDeep)
			})
		}
	})
}

// probeKind maps a ping/telnet result message to a status colour kind.
func probeKind(s string) statusKind {
	switch {
	case strings.Contains(s, "开放") || strings.Contains(s, "可达，"):
		return stOk
	case strings.Contains(s, "尚未"):
		return stIdle
	case strings.Contains(s, "…"):
		return stWarn
	default:
		return stErr
	}
}

func latencyText(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d < time.Millisecond {
		return "<1 ms"
	}
	return fmt.Sprintf("%.0f ms", float64(d)/float64(time.Millisecond))
}

func netSplitCIDR(cidr string) (string, string, error) {
	// Delegates to the probe package's parser for validation consistency.
	if _, err := probe.HostsInCIDR(cidr); err != nil {
		return "", "", err
	}
	return cidr, "", nil
}
