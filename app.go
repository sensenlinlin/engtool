package main

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// navItem is one entry of the sidebar.
type navItem struct {
	id    string
	label string
	icon  *ui.SVG
}

// navGroups lists the sidebar sections and their pages, in display order.
var navGroups = []struct {
	title string
	items []navItem
}{
	{"网络探测", []navItem{
		{"probe", "扫描 · Ping · Telnet", iconScan},
	}},
	{"收发终端", []navItem{
		{"serial", "串口", iconSerial},
		{"tcpclient", "TCP 客户端", iconPlug},
		{"tcpserver", "TCP 服务端", iconServer},
		{"udp", "UDP", iconSend},
	}},
	{"协议主站", []navItem{
		{"mqttclient", "MQTT 客户端", iconMessage},
		{"modbusrtu", "Modbus RTU", iconTable},
		{"modbustcp", "Modbus TCP", iconGlobe},
		{"iecmaster", "IEC104 主站", iconZap},
	}},
	{"文件传输", []navItem{
		{"ftpclient", "FTP 客户端", iconFolder},
		{"ftpserver", "FTP 服务端", iconServer},
	}},
	{"服务模拟", []navItem{
		{"mqttbroker", "MQTT Broker", iconRadio},
		{"modbusslave", "Modbus 从站", iconCpu},
		{"iecslave", "IEC104 从站", iconDrive},
	}},
}

// App holds every page's state and the window. Pages edit their own state
// on the main thread (inside view); background goroutines report changes
// through touch, which makes a ticker invalidate the window at most every
// 80ms so a burst of received bytes never floods the UI thread.
type App struct {
	win  *mygo.Window
	page string

	probe      *probePage
	serial     *terminalPage
	tcpClient  *terminalPage
	tcpServer  *terminalPage
	udp        *terminalPage
	mqttClient *mqttClientPage
	mqttBroker *mqttBrokerPage
	modbusRTU  *modbusMasterPage
	modbusTCP  *modbusMasterPage
	modbusSlv  *modbusSlavePage
	iecMaster  *iecMasterPage
	iecSlave   *iecSlavePage
	ftpClient  *ftpClientPage
	ftpServer  *ftpserverPage

	dirty atomic.Bool
}

func newApp() *App {
	a := &App{page: "probe"}
	a.probe = newProbePage(a)
	a.serial = newTerminalPage(a, "serial")
	a.tcpClient = newTerminalPage(a, "tcpclient")
	a.tcpServer = newTerminalPage(a, "tcpserver")
	a.udp = newTerminalPage(a, "udp")
	a.mqttClient = newMQTTClientPage(a)
	a.mqttBroker = newMQTTBrokerPage(a)
	a.modbusRTU = newModbusMasterPage(a, "rtu")
	a.modbusTCP = newModbusMasterPage(a, "tcp")
	a.modbusSlv = newModbusSlavePage(a)
	a.iecMaster = newIECMasterPage(a)
	a.iecSlave = newIECSlavePage(a)
	a.ftpClient = newFTPClientPage(a)
	a.ftpServer = newFTPServerPage(a)
	return a
}

// touch marks the view dirty; safe from any goroutine.
func (a *App) touch() {
	a.dirty.Store(true)
}

// runOnMain runs fn on the UI thread when the window event loop is running
// and inline otherwise (tests and headless previews have no loop to post to).
func (a *App) runOnMain(fn func()) {
	if a.win == nil {
		fn()
		return
	}
	mygo.RunOnMain(fn)
}

// startTicker draws at most one frame per 80ms while something changed.
func (a *App) startTicker() {
	go func() {
		t := time.NewTicker(80 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			if a.dirty.Swap(false) {
				mygo.RunOnMain(func() {
					if a.win != nil {
						a.win.Invalidate()
					}
				})
			}
		}
	}()
}

// sidebar is the dark navigation column: brand tile on top, grouped items
// in the middle and a status line at the bottom.
func (a *App) sidebar(c *ui.Context) {
	ui.Column(c).Width(222).FillHeight().Gradient(colSideTop, colSideBottom, 180).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Padding(18, 16, 14, 16).Children(func() {
			ui.Row(c).Center().Size(34, 34).Radius(10).
				Gradient(ui.Hex("#3b82f6"), colCyan, 135).
				Shadow(0, 4, 10, -2, ui.RGBA(37, 99, 235, 0.55)).Children(func() {
				ui.Icon(c, iconBolt).Size(18, 18).TextColor(ui.Hex("#ffffff"))
			})
			ui.Column(c).Gap(0).Children(func() {
				ui.Text(c, "EngTool").FontSize(16).FontWeight(700).TextColor(ui.Hex("#f8fafc"))
				ui.Text(c, "工程调试工作台").FontSize(11).TextColor(colSideMuted).LetterSpacing(0.4)
			})
		})
		ui.Divider(c).Background(colSideLine)

		ui.Column(c).Grow(1).FillWidth().Padding(8, 10).Gap(2).Children(func() {
			for _, g := range navGroups {
				ui.Text(c, g.title).FontSize(11).FontWeight(600).TextColor(colSideMuted).
					LetterSpacing(0.8).Padding(12, 10, 4, 10)
				for _, it := range g.items {
					a.sideItem(c, it)
				}
			}
		})

		ui.Divider(c).Background(colSideLine)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(11, 16, 13, 16).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(ui.Hex("#22c55e"))
			ui.Text(c, "本地运行 · 数据不出本机").FontSize(11).TextColor(colSideMuted)
		})
	})
}

// sideItem is one navigation row. The chosen page gets an accent pill; a
// resting pointer gets a faint sheen.
func (a *App) sideItem(c *ui.Context, it navItem) {
	active := a.page == it.id
	row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(6, 10).Radius(8).Cursor(ui.CursorPointer)
	row.Children(func() {
		if active {
			ui.Icon(c, it.icon).Size(16, 16).TextColor(ui.Hex("#ffffff"))
			ui.Text(c, it.label).FontSize(13).FontWeight(600).TextColor(ui.Hex("#ffffff")).Grow(1).SingleLine()
		} else {
			ui.Icon(c, it.icon).Size(16, 16).TextColor(colSideIcon)
			ui.Text(c, it.label).FontSize(13).TextColor(colSideText).Grow(1).SingleLine()
		}
	})
	hovered := row.Hovered()
	switch {
	case active:
		row.Gradient(ui.Hex("#3b7bff"), ui.Hex("#2458e6"), 90).
			Shadow(0, 5, 12, -3, ui.RGBA(37, 99, 235, 0.55))
	case hovered:
		row.Background(ui.RGBA(255, 255, 255, 0.07))
	}
	row.OnClick(func() { a.page = it.id })
}

func (a *App) view(c *ui.Context) {
	c.SetTheme(appTheme())
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.sidebar(c)
		ui.Column(c).Grow(1).FillHeight().Padding(14, 22, 12, 22).Gap(10).Clip().Children(func() {
			switch a.page {
			case "probe":
				a.probe.view(c, a)
			case "serial":
				a.serial.view(c, a)
			case "tcpclient":
				a.tcpClient.view(c, a)
			case "tcpserver":
				a.tcpServer.view(c, a)
			case "udp":
				a.udp.view(c, a)
			case "mqttclient":
				a.mqttClient.view(c, a)
			case "mqttbroker":
				a.mqttBroker.view(c, a)
			case "modbusrtu":
				a.modbusRTU.view(c, a)
			case "modbustcp":
				a.modbusTCP.view(c, a)
			case "modbusslave":
				a.modbusSlv.view(c, a)
			case "iecmaster":
				a.iecMaster.view(c, a)
			case "iecslave":
				a.iecSlave.view(c, a)
			case "ftpclient":
				a.ftpClient.view(c, a)
			case "ftpserver":
				a.ftpServer.view(c, a)
			}
		})
	})
}
