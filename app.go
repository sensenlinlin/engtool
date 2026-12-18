package main

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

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
	return a
}

// touch marks the view dirty; safe from any goroutine.
func (a *App) touch() {
	a.dirty.Store(true)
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

func (a *App) view(c *ui.Context) {
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		ui.Sidebar(c, &a.page, func() {
			ui.SidebarSection(c, "网络探测", nil, func() {
				ui.SidebarItem(c, "probe", nil, "扫描 · ping · telnet")
			})
			ui.SidebarSection(c, "收发终端", nil, func() {
				ui.SidebarItem(c, "serial", nil, "串口")
				ui.SidebarItem(c, "tcpclient", nil, "TCP 客户端")
				ui.SidebarItem(c, "tcpserver", nil, "TCP 服务端")
				ui.SidebarItem(c, "udp", nil, "UDP")
			})
			ui.SidebarSection(c, "协议主站", nil, func() {
				ui.SidebarItem(c, "mqttclient", nil, "MQTT 客户端")
				ui.SidebarItem(c, "modbusrtu", nil, "Modbus RTU")
				ui.SidebarItem(c, "modbustcp", nil, "Modbus TCP")
				ui.SidebarItem(c, "iecmaster", nil, "IEC104 主站")
			})
			ui.SidebarSection(c, "服务模拟", nil, func() {
				ui.SidebarItem(c, "mqttbroker", nil, "MQTT Broker")
				ui.SidebarItem(c, "modbusslave", nil, "Modbus 从站")
				ui.SidebarItem(c, "iecslave", nil, "IEC104 从站")
			})
		}).Width(200)
		ui.Column(c).Grow(1).FillHeight().Padding(16).Gap(10).Clip().Children(func() {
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
			}
		})
	})
}
