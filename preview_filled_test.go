package main

import (
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/probe"
	"atomgit.com/sensenlin91/engtool/internal/proto/iec104"
	"atomgit.com/sensenlin91/engtool/internal/proto/mqttx"
)

// TestRenderFilledPreviews renders pages with sample rows, results and logs
// so tables and consoles can be checked with content.
func TestRenderFilledPreviews(t *testing.T) {
	dir := os.Getenv("ENGTOOL_PREVIEW_FILLED")
	if dir == "" {
		t.Skip("set ENGTOOL_PREVIEW_FILLED to render filled previews")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	shot := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}
	tt := ui.NewTester(a.view, 1280, 820)

	// probe with hosts
	a.page = "probe"
	a.probe.hosts = []probe.Host{
		{IP: "192.168.1.1", Alive: true, Latency: 2 * time.Millisecond, Hostname: "gateway.lan", OpenPorts: []int{80, 443}},
		{IP: "192.168.1.23", Alive: true, Latency: 18 * time.Millisecond, OpenPorts: []int{22, 23, 502}},
		{IP: "192.168.1.90", Alive: true, Latency: 86 * time.Millisecond, Hostname: "plc-line2", OpenPorts: []int{502, 1883, 2404}},
		{IP: "192.168.1.200", Alive: true, Latency: 400 * time.Microsecond},
	}
	a.probe.total, a.probe.done = 254, 254
	a.probe.pingText = "192.168.1.1 可达，延迟 1.8ms"
	a.probe.telText = "192.168.1.23:23 端口开放（2ms）"
	tt.Frame()
	shot("probe_filled", tt.Image())

	// tcp client against a loopback echo server so the console has TX/RX rows
	if ln, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					_, _ = io.Copy(c, c)
				}(c)
			}
		}()
		host, port, _ := net.SplitHostPort(ln.Addr().String())
		a.page = "tcpclient"
		p := a.tcpClient
		p.host, p.port = host, port
		p.start(a)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && p.status().kind != stOk {
			time.Sleep(10 * time.Millisecond)
		}
		p.sendText = `AT+VER?\r\n`
		p.send(a)
		time.Sleep(150 * time.Millisecond)
		p.sendText = `STATUS?\r\n`
		p.send(a)
		time.Sleep(200 * time.Millisecond)
		tt.Frame()
		shot("tcpclient_filled", tt.Image())
		p.stop(a)
		_ = ln.Close()
	}

	// mqtt client with messages and logs
	a.page = "mqttclient"
	for i := 0; i < 6; i++ {
		a.mqttClient.messages = append(a.mqttClient.messages, mqttx.Message{
			Time:     time.Now(),
			Topic:    fmt.Sprintf("bench/device%s", string(rune('A'+i))),
			QoS:      byte(i % 3),
			Retained: i == 2,
			Payload:  []byte(fmt.Sprintf("hello world %d", i)),
		})
	}
	a.mqttClient.logs = []string{
		"09:12:01.120 SYS 正在连接 tcp://127.0.0.1:1883 …\n",
		"09:12:01.180 SYS 连接成功\n",
		"09:12:01.400 SYS 订阅成功: bench/# QoS 0\n",
		"09:12:05.010 TX  bench/test QoS0  hello   [68 65 6C 6C 6F]\n",
		"09:12:05.014 SYS 收到消息 bench/deviceA  QoS0  hello world\n",
		"09:12:06.300 SYS 已断开\n",
		"09:12:09.900 ERR 连接失败: dial tcp 127.0.0.1:1883: connectex: No connection could be made\n",
	}
	tt.Frame()
	shot("mqttclient_filled", tt.Image())

	// modbus master with results and frames
	a.page = "modbustcp"
	a.modbusTCP.resultsTitle = "读保持寄存器 起始 0 数量 10"
	for i, v := range []uint16{100, 200, 300, 400, 0x1234, 0, 65535, 42, 7, 9} {
		a.modbusTCP.results = append(a.modbusTCP.results, fmt.Sprintf("%5d (0x%04X) = 0x%04X  %5d  %016b", i, i, v, v, v))
	}
	a.modbusTCP.logs = []string{
		"09:20:01.001 TX  00010000000601030000000A\n",
		"09:20:01.012 RX  000100000017010314006400C8012C04D812340000FFFF002A00070009\n",
		"09:20:02.500 TX  0002000000060106000103E8\n",
		"09:20:02.511 RX  0002000000060106000103E8\n",
	}
	tt.Frame()
	shot("modbustcp_filled", tt.Image())

	// modbus slave with values
	a.page = "modbusslave"
	a.modbusSlv.area = 2
	for i := 0; i < 12; i++ {
		a.modbusSlv.bank.SetHolding(uint16(i), uint16(i*137+i*3))
	}
	a.modbusSlv.logs = []string{
		"09:30:00.100 RX  00010000000601030000000A  [读保持寄存器 起始 0 数量 10]\n",
		"09:30:00.104 TX  000100000017010314006400C8012C04D812340000FFFF002A00070009\n",
		"09:31:10.000 SYS Modbus TCP 从站已启动，监听 0.0.0.0:502（从站地址 1，任意地址请求均应答）\n",
	}
	tt.Frame()
	shot("modbusslave_filled", tt.Image())

	// modbus ASCII slave at the 1180x740 minimum window: serial settings
	// with the type switch and readable ASCII frame lines in the console.
	a.modbusSlv.mode = 2
	a.modbusSlv.logs = []string{
		"09:32:10.000 SYS Modbus ASCII 从站已启动: COM3 @9600 8N1 ASCII（从站地址 1，0 表示应答所有地址）\n",
		"09:32:12.100 RX  :010300000002FA\n",
		"09:32:12.104 TX  :010304006400C8CC\n",
	}
	ttMin := ui.NewTester(a.view, 1180, 740)
	ttMin.Frame()
	shot("modbusslave_ascii_1180", ttMin.Image())
	a.modbusSlv.mode = 0
	a.modbusSlv.logs = nil

	// iec104 master against a loopback slave, after a general interrogation
	if slave, err := iec104.Listen(iec104.SlaveOptions{Addr: "127.0.0.1:0", CommonAddr: 1, Points: iec104.DefaultPoints()}); err == nil {
		a.page = "iecmaster"
		p := a.iecMaster
		p.addr = slave.Addr()
		p.connect(a)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && p.current() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		if p.current() != nil {
			p.interrogate(a)
			time.Sleep(400 * time.Millisecond)
			tt.Frame()
			shot("iecmaster_filled", tt.Image())
			p.disconnect(a)
		}
		_ = slave.Close()
	}

	// ftp server + client against a temp directory
	ftpRoot := t.TempDir()
	for _, f := range []struct{ name, body string }{
		{"commissioning-report.txt", "EngTool bench report v0.3\n"},
		{"firmware.bin", "binary firmware image placeholder\n"},
	} {
		if err := os.WriteFile(filepath.Join(ftpRoot, f.name), []byte(f.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(ftpRoot, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ftpRoot, "logs", "run-20261219.log"), []byte("boot ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.page = "ftpserver"
	sp := a.ftpServer
	sp.addr = "127.0.0.1:0"
	sp.rootDir = ftpRoot
	sp.toggle(a)
	deadline := time.Now().Add(3 * time.Second)
	var ftpAddr string
	for time.Now().Before(deadline) {
		sp.mu.Lock()
		if sp.srv != nil {
			ftpAddr = sp.srv.Addr()
		}
		sp.mu.Unlock()
		if ftpAddr != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ftpAddr != "" {
		host, port, _ := net.SplitHostPort(ftpAddr)
		a.page = "ftpclient"
		cp := a.ftpClient
		cp.host, cp.port = host, port
		cp.dirInput = "/"
		cp.toggleConnect(a)
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			cp.mu.Lock()
			ok := cp.connected
			cp.mu.Unlock()
			if ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(120 * time.Millisecond)
		cp.selRow = 1
		tt.Frame()
		shot("ftpclient_filled", tt.Image())

		// Mid-transfer progress row at the 1180x740 minimum window.
		cp.mu.Lock()
		cp.msg = "下载 firmware.bin …"
		cp.progOn, cp.progDone, cp.progTotal = true, 102400, 262144
		cp.mu.Unlock()
		ttMin := ui.NewTester(a.view, 1180, 740)
		ttMin.Frame()
		shot("ftpclient_progress_1180", ttMin.Image())
		cp.mu.Lock()
		cp.msg = ""
		cp.progOn, cp.progDone, cp.progTotal = false, 0, 0
		cp.mu.Unlock()
		tt.Frame()

		cp.toggleConnect(a)
		time.Sleep(60 * time.Millisecond)

		a.page = "ftpserver"
		sp.refreshEntries()
		tt.Frame()
		shot("ftpserver_filled", tt.Image())
		sp.toggle(a)
		time.Sleep(30 * time.Millisecond)
	}
}
