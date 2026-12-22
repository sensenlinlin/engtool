package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/proto/modbus"
)

// TestModbusMasterFrameText checks how frames are written to the console:
// ASCII frames appear as their printable line, RTU/TCP frames as hex.
func TestModbusMasterFrameText(t *testing.T) {
	if got := modbusFrameText("ascii", []byte(":010300000002FA\r\n")); got != ":010300000002FA" {
		t.Errorf("ascii frame text = %q", got)
	}
	if got := modbusFrameText("rtu", []byte{0x01, 0x03, 0x00, 0x00}); got != "01 03 00 00" {
		t.Errorf("rtu frame text = %q", got)
	}
	if got := modbusFrameText("tcp", []byte{0x00, 0x01, 0x00, 0x00}); got != "00 01 00 00" {
		t.Errorf("tcp frame text = %q", got)
	}
}

// TestModbusMasterASCIIOption drives the RTU master page: the serial
// protocol switch defaults to RTU, ASCII is visible as an option, and
// connect() hands the serial settings to the matching constructor. The
// TCP page must not offer the option, and every connection-row control
// stays inside the 1180x740 minimum window.
func TestModbusMasterASCIIOption(t *testing.T) {
	a := newApp()
	p := a.modbusRTU
	if p.serialProto != "RTU" {
		t.Fatalf("default serialProto = %q, want RTU", p.serialProto)
	}
	if p.title() != "Modbus RTU 主站" || strings.Contains(p.subtitle(), "ASCII") {
		t.Errorf("default title/subtitle = %q / %q", p.title(), p.subtitle())
	}
	if a.modbusTCP.ascii() {
		t.Error("TCP master must never report ascii mode")
	}

	// Substitute both constructors so the test records which one connect()
	// picks and does not touch a real serial port.
	origRTU, origASCII := modbusOpenRTU, modbusOpenASCII
	defer func() { modbusOpenRTU, modbusOpenASCII = origRTU, origASCII }()
	var calls []string
	var lastCfg modbus.RTUConfig
	modbusOpenRTU = func(cfg modbus.RTUConfig) (*modbus.Master, error) {
		calls = append(calls, "rtu")
		lastCfg = cfg
		return nil, errors.New("模拟串口不可用")
	}
	modbusOpenASCII = func(cfg modbus.RTUConfig) (*modbus.Master, error) {
		calls = append(calls, "ascii")
		lastCfg = cfg
		return nil, errors.New("模拟串口不可用")
	}

	a.page = "modbusrtu"
	tt := ui.NewTester(a.view, 1180, 740)
	tt.Frame()
	if !tt.HasText("串口协议") || !tt.HasText("RTU") {
		t.Fatalf("RTU page missing 串口协议 / RTU: %q", tt.Texts())
	}
	// Opening the select shows the ASCII option; picking it switches the
	// page mode.
	if err := tt.Click("RTU"); err != nil {
		t.Fatalf("open 串口协议 select: %v", err)
	}
	tt.Frame()
	if !tt.HasText("ASCII") {
		t.Fatalf("串口协议 select should offer ASCII: %q", tt.Texts())
	}
	if err := tt.Click("ASCII"); err != nil {
		t.Fatalf("pick ASCII: %v", err)
	}
	tt.Frame()
	if p.serialProto != "ASCII" {
		t.Fatalf("serialProto after picking ASCII = %q", p.serialProto)
	}

	// Default: connect uses RTU with the form's serial settings.
	p.serialProto = "RTU"
	p.portName, p.baud, p.dataBits, p.parity, p.stopBits, p.unit = "COM7", "19200", "8", "偶", "1", "5"
	p.connect(a)
	if len(calls) != 1 || calls[0] != "rtu" {
		t.Fatalf("default connect calls = %v, want [rtu]", calls)
	}
	if lastCfg.Port != "COM7" || lastCfg.Baud != 19200 || lastCfg.Unit != 5 || lastCfg.Parity != "even" || lastCfg.Timeout <= 0 {
		t.Errorf("RTU cfg = %+v", lastCfg)
	}
	if p.lastErr == "" || !strings.Contains(p.lastErr, "模拟串口不可用") {
		t.Errorf("RTU connect error = %q", p.lastErr)
	}

	// Switching to ASCII changes the title, subtitle and the constructor.
	p.serialProto = "ASCII"
	if p.title() != "Modbus ASCII 主站" || !strings.Contains(p.subtitle(), "ASCII") {
		t.Errorf("ASCII title/subtitle = %q / %q", p.title(), p.subtitle())
	}
	p.connect(a)
	if len(calls) != 2 || calls[1] != "ascii" {
		t.Fatalf("connect calls = %v, want [rtu ascii]", calls)
	}
	if lastCfg.Port != "COM7" || lastCfg.Baud != 19200 || lastCfg.Unit != 5 || lastCfg.Parity != "even" {
		t.Errorf("ASCII cfg = %+v", lastCfg)
	}
	tt.Frame()
	if !tt.HasText("Modbus ASCII 主站") || !tt.HasText("模拟串口不可用") {
		t.Errorf("ASCII view texts = %q", tt.Texts())
	}

	// Every connection-row control stays inside the 1180x740 window.
	for _, label := range []string{"串口", "串口协议", "波特率", "数据位", "校验", "停止位", "从站地址", "连接"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("label %q not rendered", label)
			continue
		}
		if r.X < 0 || r.Y < 0 || r.X+r.W > 1180 || r.Y+r.H > 740 {
			t.Errorf("label %q at %+v overflows 1180x740", label, r)
		}
	}

	// The TCP master page has no serial protocol switch.
	a.page = "modbustcp"
	tt.Frame()
	if tt.HasText("串口协议") {
		t.Error("TCP master page must not show 串口协议")
	}
	if tt.HasText("ASCII") {
		t.Errorf("TCP master page unexpectedly mentions ASCII: %q", tt.Texts())
	}
}
