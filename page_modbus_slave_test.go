package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/proto/modbus"
)

// TestModbusSlaveASCIIOption drives the slave page: the type switch offers
// Modbus ASCII next to TCP/RTU, start() hands the serial settings to the
// ASCII constructor, and every control fits the 1180x740 minimum window.
func TestModbusSlaveASCIIOption(t *testing.T) {
	a := newApp()
	p := a.modbusSlv
	if p.mode != 0 {
		t.Fatalf("default slave mode = %d, want 0 (TCP)", p.mode)
	}

	orig := modbusStartASCIISlave
	defer func() { modbusStartASCIISlave = orig }()
	var calls int
	var gotCfg modbus.RTUConfig
	modbusStartASCIISlave = func(cfg modbus.RTUConfig, bank *modbus.Bank) (*modbus.ASCIISlave, error) {
		calls++
		gotCfg = cfg
		if bank != p.bank {
			t.Errorf("start passed a different bank")
		}
		return nil, errors.New("模拟串口不可用")
	}

	a.page = "modbusslave"
	tt := ui.NewTester(a.view, 1180, 740)
	tt.Frame()
	if !tt.HasText("Modbus ASCII") {
		t.Fatalf("slave type switch should offer Modbus ASCII: %q", tt.Texts())
	}

	// Picking Modbus ASCII switches the form to serial settings.
	if err := tt.Click("Modbus ASCII"); err != nil {
		t.Fatalf("pick Modbus ASCII: %v", err)
	}
	tt.Frame()
	if p.mode != 2 {
		t.Fatalf("mode after picking Modbus ASCII = %d, want 2", p.mode)
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "TCP / RTU / ASCII 从站") {
		t.Errorf("ASCII slave subtitle missing: %q", tt.Texts())
	}
	if !tt.HasText("串口") || !tt.HasText("波特率") || !tt.HasText("启动从站") {
		t.Errorf("ASCII slave view missing serial controls: %q", tt.Texts())
	}
	// ASCII frames are logged as readable text, TCP/RTU frames as hex.
	if got := p.slaveFrameText([]byte(":010300000002FA\r\n")); got != ":010300000002FA" {
		t.Errorf("ASCII slave frame text = %q", got)
	}
	p.mode = 0
	if got := p.slaveFrameText([]byte{0x01, 0x03, 0x00}); got != "01 03 00" {
		t.Errorf("TCP slave frame text = %q", got)
	}
	p.mode = 2

	// Minimum window: every connection-row control stays inside 1180x740.
	for _, label := range []string{"从站类型", "串口", "波特率", "数据位", "校验", "停止位", "从站地址", "启动从站"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("label %q not rendered", label)
			continue
		}
		if r.X < 0 || r.Y < 0 || r.X+r.W > 1180 || r.Y+r.H > 740 {
			t.Errorf("label %q at %+v overflows 1180x740", label, r)
		}
	}

	// Invalid baud rate is rejected before touching the serial port.
	p.baud = "abc"
	p.start(a)
	if p.lastErr != "波特率无效" || calls != 0 {
		t.Fatalf("bad baud: lastErr=%q calls=%d, want 波特率无效 / 0", p.lastErr, calls)
	}

	// start() hands the serial settings to StartASCIISlave.
	p.portName, p.baud, p.dataBits, p.parity, p.stopBits, p.unit = "COM7", "19200", "7", "偶", "1", "5"
	p.start(a)
	if calls != 1 {
		t.Fatalf("StartASCIISlave calls = %d, want 1", calls)
	}
	if gotCfg.Port != "COM7" || gotCfg.Baud != 19200 || gotCfg.DataBits != 7 || gotCfg.Parity != "even" || gotCfg.StopBits != 1 || gotCfg.Unit != 5 {
		t.Errorf("ASCII slave cfg = %+v", gotCfg)
	}
	if p.lastErr == "" || !strings.Contains(p.lastErr, "模拟串口不可用") {
		t.Errorf("start error = %q", p.lastErr)
	}
	if p.running() {
		t.Error("slave must not report running after a failed start")
	}

	// Switching back to TCP restores the listen address field.
	p.mode = 0
	tt.Frame()
	if !tt.HasText("监听地址") || tt.HasText("波特率") {
		t.Errorf("TCP view controls wrong: %q", tt.Texts())
	}
}
