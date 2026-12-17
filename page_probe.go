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
	t := c.Theme()
	pageTitle(c, "网络探测", "局域网扫描、ping 延迟、telnet 端口连通性")

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.cidr).Label("网段 (CIDR)").Placeholder("192.168.1.0/24").Width(180)
			ui.TextInput(c, &p.ports).Label("探测端口（逗号 / 范围）").Placeholder("22,23,80,443,502").Width(230)
			ui.TextInput(c, &p.timeoutMs).Label("超时 ms").Width(84)
			ui.TextInput(c, &p.concurrency).Label("并发").Width(70)
			ui.Checkbox(c, &p.usePing, "ICMP ping")
			if ui.Button(c, "填入本机网段").Clicked() {
				if cs := probe.LocalCIDRs(); len(cs) > 0 {
					p.cidr = cs[0]
				}
			}
			p.mu.Lock()
			scanning := p.scanning
			p.mu.Unlock()
			if scanning {
				if ui.Button(c, "停止扫描").Clicked() {
					p.stopScan(a)
				}
			} else if ui.PrimaryButton(c, "开始扫描").Clicked() {
				p.startScan(a)
			}
		})
		ui.Row(c).Wrap().Gap(14).AlignItems(ui.Center).Children(func() {
			p.mu.Lock()
			scanning, done, total, n, scanErr := p.scanning, p.done, p.total, len(p.hosts), p.scanErr
			p.mu.Unlock()
			switch {
			case scanErr != "":
				ui.Text(c, scanErr).FontSize(12).TextColor(t.Danger)
			case scanning:
				ui.Text(c, fmt.Sprintf("扫描中… 已完成 %d / %d，发现 %d 台主机", done, total, n)).FontSize(12).TextColor(t.Warning)
			case n > 0 || total > 0:
				ui.Text(c, fmt.Sprintf("扫描完成：共 %d 个地址，发现 %d 台主机（ping 或端口可达）", total, n)).FontSize(12).TextColor(t.Success)
			default:
				hint(c, "主机存活判定：ICMP ping 有回应，或任一探测端口 TCP 可连接。")
			}
		})
	})

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.pingHost).Label("Ping 目标").Width(170)
			if ui.Button(c, "Ping").Clicked() {
				p.doPing(a)
			}
			p.mu.Lock()
			pt := p.pingText
			p.mu.Unlock()
			ui.Text(c, pt).FontSize(12)

			ui.Divider(c).Width(1).Height(28)

			ui.TextInput(c, &p.telHost).Label("Telnet 主机").Width(170)
			ui.TextInput(c, &p.telPort).Label("端口").Width(70)
			if ui.Button(c, "Telnet 检测").Clicked() {
				p.doTelnet(a)
			}
			p.mu.Lock()
			tt := p.telText
			p.mu.Unlock()
			ui.Text(c, tt).FontSize(12)
		})
	})

	p.mu.Lock()
	hosts := append([]probe.Host(nil), p.hosts...)
	p.mu.Unlock()

	ui.Column(c).Grow(1).FillWidth().Padding(8).Radius(10).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).Gap(8).Padding(0, 4, 6, 4).Children(func() {
			ui.Text(c, "IP 地址").FontSize(12).Bold().Width(140)
			ui.Text(c, "延迟").FontSize(12).Bold().Width(90)
			ui.Text(c, "主机名").FontSize(12).Bold().Width(170)
			ui.Text(c, "开放端口").FontSize(12).Bold().Grow(1)
		})
		ui.List(c, &p.listState, len(hosts), func(i int) {
			h := hosts[i]
			ui.Row(c).Gap(8).Padding(2, 4).Children(func() {
				ui.Text(c, h.IP).Font("monospace").FontSize(12).Width(140).Selectable()
				ui.Text(c, latencyText(h.Latency)).FontSize(12).Width(90)
				name := h.Hostname
				if name == "" {
					name = "—"
				}
				ui.Text(c, name).FontSize(12).Width(170)
				ui.Text(c, portsText(h.OpenPorts)).FontSize(12).Grow(1)
			})
		}).Grow(1).FillWidth().Children(func() {
			if len(hosts) == 0 {
				ui.Text(c, "尚无结果。填写网段与要探测的端口（如 23 用于 telnet、502 用于 Modbus、1883 用于 MQTT、2404 用于 IEC104），点“开始扫描”。").TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
	})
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

func portsText(ports []int) string {
	if len(ports) == 0 {
		return "—（仅 ping 可达）"
	}
	parts := make([]string, len(ports))
	for i, port := range ports {
		parts[i] = strconv.Itoa(port)
	}
	return strings.Join(parts, ", ")
}

func netSplitCIDR(cidr string) (string, string, error) {
	// Delegates to the probe package's parser for validation consistency.
	if _, err := probe.HostsInCIDR(cidr); err != nil {
		return "", "", err
	}
	return cidr, "", nil
}
