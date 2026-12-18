package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/codec"
	"atomgit.com/sensenlin91/engtool/internal/link"
	"atomgit.com/sensenlin91/engtool/internal/session"
)

var baudChoices = []string{"1200", "2400", "4800", "9600", "19200", "38400", "57600", "115200"}

// terminalPage is the raw byte terminal for serial, TCP client, TCP server
// and UDP. All four share the codec, log, timed-send and recording logic;
// only the configuration row and the link they start differ.
type terminalPage struct {
	app   *App
	kind  string // serial, tcpclient, tcpserver, udp
	title string

	// configuration (edited on the main thread)
	portName      string
	baud          string
	dataBits      string
	parity        string
	stopBits      string
	host          string
	port          string
	listen        string
	udpLocal      string
	udpRemote     string
	autoReconnect bool

	// sending and display (main thread)
	inputMode   int
	displayMode int
	sendText    string
	timedOn     bool
	timedMs     string
	recording   bool
	recPath     string
	recBase     string // reused when reconnecting so one run keeps one file set
	clientID    string
	lastErr     string

	// runtime (guarded by mu)
	mu        sync.Mutex
	sess      *session.Session
	srv       *link.TCPServer
	clients   []link.ClientInfo
	timedStop chan struct{}
	srvLog    *logRing

	// view caches
	log      termLog
	logState ui.ListState
}

func newTerminalPage(app *App, kind string) *terminalPage {
	p := &terminalPage{app: app, kind: kind, timedMs: "1000", clientID: "0"}
	p.logState.FollowEnd = true
	switch kind {
	case "serial":
		p.title = "串口"
		p.portName = "COM3"
		p.baud, p.dataBits, p.parity, p.stopBits = "9600", "8", "无", "1"
		p.autoReconnect = true
	case "tcpclient":
		p.title = "TCP 客户端"
		p.host, p.port = "127.0.0.1", "9000"
		p.autoReconnect = true
	case "tcpserver":
		p.title = "TCP 服务端"
		p.listen = "0.0.0.0:9000"
		p.srvLog = newLogRing(2000, app.touch)
	case "udp":
		p.title = "UDP"
		p.udpLocal = "0.0.0.0:9000"
	}
	return p
}

func codecMode(inputMode int) codec.Mode {
	if inputMode == 1 {
		return codec.HEX
	}
	return codec.ASCII
}

func (p *terminalPage) currentSess() *session.Session {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sess
}

func (p *terminalPage) running() bool {
	if p.kind == "tcpserver" {
		p.mu.Lock()
		srv := p.srv
		p.mu.Unlock()
		return srv != nil && srv.State() == link.StateListening
	}
	s := p.currentSess()
	if s == nil {
		return false
	}
	switch s.State() {
	case session.StateConnecting, session.StateOnline, session.StateReconnecting:
		return true
	}
	return false
}

func (p *terminalPage) fail(a *App, msg string) {
	p.lastErr = msg
	a.touch()
}

// ---------------------------------------------------------------------------
// actions

func (p *terminalPage) start(a *App) {
	p.lastErr = ""
	if p.kind == "tcpserver" {
		p.startServer(a)
		return
	}
	var l link.Link
	switch p.kind {
	case "serial":
		baud, err := strconv.Atoi(strings.TrimSpace(p.baud))
		if err != nil {
			p.fail(a, "波特率无效")
			return
		}
		db, _ := strconv.Atoi(p.dataBits)
		sb, _ := strconv.Atoi(p.stopBits)
		par := map[string]string{"无": "none", "奇": "odd", "偶": "even"}[p.parity]
		sl, err := link.NewSerial(link.SerialConfig{Port: strings.TrimSpace(p.portName), Baud: baud, DataBits: db, Parity: par, StopBits: sb})
		if err != nil {
			p.fail(a, err.Error())
			return
		}
		l = sl
	case "tcpclient":
		host := strings.TrimSpace(p.host)
		port := strings.TrimSpace(p.port)
		if host == "" {
			p.fail(a, "请填写主机地址")
			return
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			p.fail(a, "端口须为 1~65535 的数字")
			return
		}
		l = link.NewTCPClient(net.JoinHostPort(host, port), 3*time.Second)
	case "udp":
		l = link.NewUDP(strings.TrimSpace(p.udpLocal), strings.TrimSpace(p.udpRemote))
	}
	s := session.New(session.Options{
		Link:          l,
		AutoReconnect: p.autoReconnect,
		ReconnectMin:  300 * time.Millisecond,
		ReconnectMax:  5 * time.Second,
		RingSize:      2000,
		OnChange:      a.touch,
	})
	p.mu.Lock()
	old := p.sess
	p.sess = s
	p.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	if p.recording {
		// The old session closed its recorder when it stopped; start a new one.
		p.recording = false
		p.recPath = ""
	}
	p.log.invalidate()
	if err := s.Start(); err != nil {
		p.fail(a, err.Error())
		return
	}
	if p.timedOn {
		if err := p.restartTimed(s); err != nil {
			p.timedOn = false
			p.lastErr = err.Error()
		}
	}
	a.touch()
}

func (p *terminalPage) stop(a *App) {
	if p.kind == "tcpserver" {
		p.stopServer(a)
		return
	}
	if s := p.currentSess(); s != nil {
		s.Stop()
	}
	p.timedOn = false
	p.recording = false
	p.recPath = ""
	a.touch()
}

func (p *terminalPage) startServer(a *App) {
	addr := strings.TrimSpace(p.listen)
	if addr == "" {
		p.fail(a, "请填写监听地址，例如 0.0.0.0:9000")
		return
	}
	if !strings.Contains(addr, ":") {
		addr = ":" + addr
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.fail(a, "监听地址无效: "+err.Error())
		return
	}
	log := p.srvLog
	srv := link.NewTCPServer(link.TCPServerOptions{
		Addr: addr,
		OnData: func(id int, remote string, data []byte) {
			log.add(session.Entry{Time: time.Now(), Dir: "RX", Tag: fmt.Sprintf("客户端#%d", id), Data: data})
		},
		OnClients: func(cl []link.ClientInfo, event string) {
			p.mu.Lock()
			p.clients = cl
			p.mu.Unlock()
			switch event {
			case "connect":
				log.sys(fmt.Sprintf("客户端接入，当前 %d 个连接", len(cl)))
			case "disconnect":
				log.sys(fmt.Sprintf("客户端断开，当前 %d 个连接", len(cl)))
			}
			a.touch()
		},
	})
	p.mu.Lock()
	old := p.srv
	p.srv = srv
	p.clients = nil
	p.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	if err := srv.Start(); err != nil {
		p.mu.Lock()
		p.srv = nil
		p.mu.Unlock()
		log.err(err.Error())
		p.fail(a, err.Error())
		return
	}
	log.sys("开始监听 " + srv.Addr())
	if p.timedOn {
		p.startServerTimed()
	}
	a.touch()
}

func (p *terminalPage) stopServer(a *App) {
	p.mu.Lock()
	stop := p.timedStop
	p.timedStop = nil
	srv := p.srv
	p.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if p.recording {
		p.srvLog.StopRecord()
		p.recording = false
		p.recPath = ""
	}
	if srv != nil {
		srv.Stop()
		p.srvLog.sys("已停止监听")
	}
	p.timedOn = false
	a.touch()
}

func (p *terminalPage) send(a *App) {
	p.lastErr = ""
	data, err := codec.ParseInput(p.sendText, codecMode(p.inputMode))
	if err != nil {
		p.fail(a, "发送内容无效: "+err.Error())
		return
	}
	if len(data) == 0 {
		p.fail(a, "发送内容为空")
		return
	}
	if p.kind == "tcpserver" {
		p.mu.Lock()
		srv := p.srv
		p.mu.Unlock()
		if srv == nil || srv.State() != link.StateListening {
			p.fail(a, "服务端未启动")
			return
		}
		id, _ := strconv.Atoi(strings.TrimSpace(p.clientID))
		tag := "全部客户端"
		if id > 0 {
			tag = fmt.Sprintf("客户端#%d", id)
		}
		n, err := srv.Send(id, data)
		if n > 0 {
			p.srvLog.add(session.Entry{Time: time.Now(), Dir: "TX", Tag: tag, Data: data})
		}
		if err != nil {
			p.fail(a, "发送失败: "+err.Error())
			return
		}
		a.touch()
		return
	}
	s := p.currentSess()
	if s == nil {
		p.fail(a, "尚未连接")
		return
	}
	if err := s.Write(data, ""); err != nil {
		p.fail(a, "发送失败: "+err.Error())
		return
	}
	a.touch()
}

func (p *terminalPage) clearLog(a *App) {
	if p.kind == "tcpserver" {
		p.srvLog.Clear()
	} else if s := p.currentSess(); s != nil {
		s.Clear()
	}
	p.log.invalidate()
	a.touch()
}

func (p *terminalPage) parseTimed() ([]byte, time.Duration, error) {
	data, err := codec.ParseInput(p.sendText, codecMode(p.inputMode))
	if err != nil {
		return nil, 0, fmt.Errorf("定时发送内容无效: %w", err)
	}
	if len(data) == 0 {
		return nil, 0, errors.New("定时发送内容为空")
	}
	ms, err := strconv.Atoi(strings.TrimSpace(p.timedMs))
	if err != nil || ms < 10 {
		return nil, 0, errors.New("定时周期须为不小于 10 的毫秒数")
	}
	return data, time.Duration(ms) * time.Millisecond, nil
}

func (p *terminalPage) restartTimed(s *session.Session) error {
	if s == nil {
		return errors.New("请先连接后再开启定时发送")
	}
	data, interval, err := p.parseTimed()
	if err != nil {
		return err
	}
	return s.StartTimed(data, interval)
}

func (p *terminalPage) startServerTimed() {
	data, interval, err := p.parseTimed()
	if err != nil {
		p.timedOn = false
		p.lastErr = err.Error()
		return
	}
	id, _ := strconv.Atoi(strings.TrimSpace(p.clientID))
	tag := "定时·全部"
	if id > 0 {
		tag = fmt.Sprintf("定时·#%d", id)
	}
	stop := make(chan struct{})
	p.mu.Lock()
	p.timedStop = stop
	p.mu.Unlock()
	p.srvLog.sys(fmt.Sprintf("定时发送已启动: 每 %v 发送 %d 字节", interval, len(data)))
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				p.mu.Lock()
				srv := p.srv
				p.mu.Unlock()
				if srv == nil || srv.State() != link.StateListening {
					continue
				}
				n, err := srv.Send(id, data)
				if err != nil {
					p.srvLog.add(session.Entry{Time: time.Now(), Dir: "ERR", Tag: "定时", Message: err.Error()})
				} else if n > 0 {
					p.srvLog.add(session.Entry{Time: time.Now(), Dir: "TX", Tag: tag, Data: data})
				}
			}
		}
	}()
}

func (p *terminalPage) syncTimed(a *App) {
	p.lastErr = ""
	if p.kind == "tcpserver" {
		p.mu.Lock()
		stop := p.timedStop
		p.timedStop = nil
		p.mu.Unlock()
		if stop != nil {
			close(stop)
		}
		if p.timedOn {
			p.startServerTimed()
		} else if p.srvLog != nil {
			p.srvLog.sys("定时发送已停止")
		}
		a.touch()
		return
	}
	s := p.currentSess()
	if !p.timedOn {
		if s != nil {
			s.StopTimed()
		}
		a.touch()
		return
	}
	if err := p.restartTimed(s); err != nil {
		p.timedOn = false
		p.lastErr = err.Error()
	}
	a.touch()
}

func (p *terminalPage) syncRecord(a *App) {
	p.lastErr = ""
	if p.kind == "tcpserver" {
		if p.recording {
			path, err := p.srvLog.StartRecord(newRecordBase("tcpserver"))
			if err != nil {
				p.recording = false
				p.lastErr = "开始存盘失败: " + err.Error()
			} else {
				p.recPath = path
			}
		} else {
			p.srvLog.StopRecord()
			p.recPath = ""
		}
		a.touch()
		return
	}
	s := p.currentSess()
	if !p.recording {
		if s != nil {
			s.StopRecord()
		}
		p.recPath = ""
		a.touch()
		return
	}
	if s == nil {
		p.recording = false
		p.fail(a, "请先连接后再开启接收存盘")
		return
	}
	logPath, _, err := s.StartRecord(newRecordBase(p.kind))
	if err != nil {
		p.recording = false
		p.fail(a, "开始存盘失败: "+err.Error())
		return
	}
	p.recPath = logPath
	a.touch()
}

// ---------------------------------------------------------------------------
// log sources

func (p *terminalPage) logRevision() int64 {
	if p.kind == "tcpserver" {
		return p.srvLog.Revision()
	}
	if s := p.currentSess(); s != nil {
		return s.Revision()
	}
	return 0
}

func (p *terminalPage) logSnapshot() []session.Entry {
	if p.kind == "tcpserver" {
		return p.srvLog.Snapshot()
	}
	if s := p.currentSess(); s != nil {
		return s.Snapshot()
	}
	return nil
}

type statusInfo struct {
	state  string // short state word for the pill
	detail string // statistics or the reason, muted
	kind   statusKind
}

func (p *terminalPage) status() statusInfo {
	if p.kind == "tcpserver" {
		p.mu.Lock()
		srv := p.srv
		clients := len(p.clients)
		p.mu.Unlock()
		if srv == nil || srv.State() != link.StateListening {
			return statusInfo{"未监听", "", stIdle}
		}
		return statusInfo{"监听中", fmt.Sprintf("%s · 客户端 %d 个", srv.Addr(), clients), stOk}
	}
	s := p.currentSess()
	if s == nil {
		return statusInfo{"未连接", "", stIdle}
	}
	rx, tx, re := s.Stats()
	switch s.State() {
	case session.StateOnline:
		return statusInfo{"在线", fmt.Sprintf("RX %d 字节 · TX %d 字节 · 重连 %d 次", rx, tx, re), stOk}
	case session.StateConnecting:
		return statusInfo{"连接中", "", stWarn}
	case session.StateReconnecting:
		msg := fmt.Sprintf("连接断开，自动重连中 · 重连 %d 次", re)
		if e := s.LastError(); e != "" {
			msg += " · " + e
		}
		return statusInfo{"重连中", msg, stWarn}
	case session.StateError:
		return statusInfo{"连接失败", fmt.Sprintf("%s · RX %d / TX %d 字节", s.LastError(), rx, tx), stErr}
	default:
		return statusInfo{"已断开", fmt.Sprintf("RX %d 字节 · TX %d 字节 · 重连 %d 次", rx, tx, re), stIdle}
	}
}

// ---------------------------------------------------------------------------
// view

// headIcon picks the icon for the connection card of this transport.
func (p *terminalPage) headIcon() *ui.SVG {
	switch p.kind {
	case "serial":
		return iconSerial
	case "tcpserver":
		return iconServer
	case "udp":
		return iconSend
	default:
		return iconPlug
	}
}

func (p *terminalPage) view(c *ui.Context, a *App) {
	pageTitle(c, p.title, p.subtitle())

	st := p.status()
	card(c, func() {
		cardHead(c, p.headIcon(), "连接设置")
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			switch p.kind {
			case "serial":
				labeled(c, "串口", func() { ui.TextInput(c, &p.portName).Placeholder("COM3").Width(110) })
				labeled(c, "波特率", func() { ui.Select(c, &p.baud, baudChoices) })
				labeled(c, "数据位", func() { ui.Select(c, &p.dataBits, []string{"8", "7", "6", "5"}) })
				labeled(c, "校验", func() { ui.Select(c, &p.parity, []string{"无", "奇", "偶"}) })
				labeled(c, "停止位", func() { ui.Select(c, &p.stopBits, []string{"1", "2"}) })
			case "tcpclient":
				labeled(c, "主机", func() { ui.TextInput(c, &p.host).Placeholder("127.0.0.1").Width(180) })
				labeled(c, "端口", func() { ui.TextInput(c, &p.port).Width(90) })
			case "tcpserver":
				labeled(c, "监听地址", func() { ui.TextInput(c, &p.listen).Placeholder("0.0.0.0:9000").Width(190) })
			case "udp":
				labeled(c, "本地绑定", func() { ui.TextInput(c, &p.udpLocal).Placeholder("0.0.0.0:9000").Width(180) })
				labeled(c, "远端地址（可留空）", func() { ui.TextInput(c, &p.udpRemote).Placeholder("127.0.0.1:9000").Width(200) })
			}
			if p.kind != "tcpserver" {
				action(c, func() { ui.Checkbox(c, &p.autoReconnect, "断线自动重连") })
			}
			action(c, func() {
				if p.running() {
					if btn(c, iconStop, p.stopLabel()).Clicked() {
						p.stop(a)
					}
				} else if primaryBtn(c, iconPlug, p.startLabel()).Clicked() {
					p.start(a)
				}
			})
		})
		if p.kind == "serial" {
			if ports := link.SerialPorts(); len(ports) > 0 {
				note(c, iconInfo, "系统检测到的串口: "+strings.Join(ports, "  "))
			}
		}
		if p.kind == "tcpserver" {
			p.mu.Lock()
			clients := append([]link.ClientInfo(nil), p.clients...)
			p.mu.Unlock()
			if len(clients) > 0 {
				parts := make([]string, 0, len(clients))
				for _, cl := range clients {
					parts = append(parts, fmt.Sprintf("#%d %s", cl.ID, cl.Remote))
				}
				note(c, iconServer, "已连接的客户端: "+strings.Join(parts, " · "))
			}
		}
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			pill(c, st.kind, st.state)
			if st.detail != "" {
				ui.Text(c, st.detail).FontSize(12).TextColor(colMuted)
			}
			if p.lastErr != "" {
				ui.Text(c, p.lastErr).FontSize(12).TextColor(colRedDeep)
			}
		})
	})

	card(c, func() {
		cardHead(c, iconSliders, "发送与显示")
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			labeled(c, "发送格式", func() { ui.Segmented(c, &p.inputMode, "ASCII", "HEX") })
			labeled(c, "显示格式", func() { ui.Segmented(c, &p.displayMode, "ASCII", "HEX", "双显") })
			action(c, func() {
				if ui.Checkbox(c, &p.timedOn, "定时发送").Changed() {
					p.syncTimed(a)
				}
			})
			labeled(c, "周期 ms", func() { ui.TextInput(c, &p.timedMs).Width(90) })
			if p.kind == "tcpserver" {
				labeled(c, "目标客户端(0=全部)", func() { ui.TextInput(c, &p.clientID).Width(100) })
			}
			action(c, func() {
				if ui.Checkbox(c, &p.recording, "接收存盘").Changed() {
					p.syncRecord(a)
				}
			})
		})
		if p.recording && p.recPath != "" {
			note(c, iconDownload, "存盘中: "+p.recPath)
		}
		ui.TextArea(c, &p.sendText).Height(50).Placeholder(`发送内容：HEX 如 01 03 00 00 00 0A；ASCII 支持 \r \n \t \xNN 转义`)
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			if primaryBtn(c, iconSend, "发送").Clicked() {
				p.send(a)
			}
			if btn(c, iconTrash, "清空日志").Clicked() {
				p.clearLog(a)
			}
			ui.Spacer(c)
			hint(c, fmt.Sprintf("输入格式 %s · 定时周期 %s ms", codecMode(p.inputMode), p.timedMs))
		})
	})

	lines := p.log.refresh(p.logRevision(), session.DisplayMode(p.displayMode), p.logSnapshot)
	logPanel(c, lines, &p.logState, p.emptyHint())
}

func (p *terminalPage) startLabel() string {
	switch p.kind {
	case "serial":
		return "打开串口"
	case "tcpserver":
		return "开始监听"
	case "udp":
		return "打开"
	default:
		return "连接"
	}
}

func (p *terminalPage) stopLabel() string {
	switch p.kind {
	case "serial":
		return "关闭串口"
	case "tcpserver":
		return "停止监听"
	case "udp":
		return "关闭"
	default:
		return "断开"
	}
}

func (p *terminalPage) subtitle() string {
	switch p.kind {
	case "serial":
		return "RS232 / RS485 原始字节收发"
	case "tcpclient":
		return "主动连接远端 TCP 服务，断线可自动重连"
	case "tcpserver":
		return "监听端口，多客户端接入，按客户端编号回复或广播"
	default:
		return "UDP 单播 / 广播，未填远端时回复最后发来数据的一方"
	}
}

func (p *terminalPage) emptyHint() string {
	switch p.kind {
	case "tcpserver":
		return "尚未监听，或还没有收发数据。填写监听地址后点“开始监听”。"
	default:
		return "尚无日志。填写连接参数并点“" + p.startLabel() + "”，收到的数据会显示在这里。"
	}
}
