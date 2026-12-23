package main

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestEveryPageRenders(t *testing.T) {
	a := newApp()
	pages := []struct {
		id    string
		title string
	}{
		{"probe", "网络探测"},
		{"serial", "RS232 / RS485 原始字节收发"},
		{"tcpclient", "主动连接远端 TCP 服务"},
		{"tcpserver", "监听端口，多客户端接入"},
		{"udp", "UDP 单播 / 广播"},
		{"mqttclient", "连接 Broker、订阅主题"},
		{"mqttbroker", "内置 MQTT 3.1.1/5.0 Broker"},
		{"modbusrtu", "串口 Modbus RTU 主站"},
		{"modbustcp", "Modbus TCP 主站（MBAP）"},
		{"modbusslave", "Modbus TCP / RTU / ASCII 从站"},
		{"iecmaster", "IEC 60870-5-104 控制站"},
		{"iecslave", "被控站：应答 STARTDT/TESTFR"},
		{"ftpclient", "连接 FTP 服务器"},
		{"ftpserver", "内置 FTP 服务器"},
	}
	tt := ui.NewTester(a.view, 1280, 820)
	for _, pg := range pages {
		a.page = pg.id
		tt.Frame()
		if !tt.HasText(pg.title) {
			t.Errorf("page %q should show %q; texts: %q", pg.id, pg.title, tt.Texts())
		}
	}
}

func TestSidebarNavigation(t *testing.T) {
	a := newApp()
	tt := ui.NewTester(a.view, 1280, 820)
	if !tt.HasText("网络探测") {
		t.Fatalf("default page should be the probe page, texts %q", tt.Texts())
	}
	if err := tt.Click("MQTT 客户端"); err != nil {
		t.Fatalf("click MQTT 客户端: %v", err)
	}
	if a.page != "mqttclient" {
		t.Fatalf("page = %q, want mqttclient", a.page)
	}
	tt.Frame()
	if !tt.HasText("连接 Broker、订阅主题") {
		t.Errorf("MQTT client page did not render: %q", tt.Texts())
	}
	if err := tt.Click("MQTT Broker"); err != nil {
		t.Fatalf("click MQTT Broker: %v", err)
	}
	if a.page != "mqttbroker" {
		t.Fatalf("page = %q, want mqttbroker", a.page)
	}
}

// TestTerminalSendReceiveThroughView drives the TCP client page's own
// methods (what its buttons call) against a local echo server and checks
// the log reaches the rendered view.
func TestTerminalSendReceiveThroughView(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())

	a := newApp()
	tt := ui.NewTester(a.view, 1280, 820)
	a.page = "tcpclient"
	tt.Frame()
	p := a.tcpClient
	p.host, p.port = host, port
	p.autoReconnect = true
	p.sendText = "PING-ENGTOOL"
	p.inputMode = 0
	p.start(a)
	defer p.stop(a)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if p.status().kind == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := p.status(); st.kind != 1 {
		t.Fatalf("session did not come online: %+v lastErr=%q", st, p.lastErr)
	}
	p.send(a)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("RX PING-ENGTOOL") {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("echo never appeared in the view; last texts: %q", tt.Texts())
}
