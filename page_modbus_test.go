package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/proto/modbus"
)

func TestParseRegList(t *testing.T) {
	got, err := parseRegList("100, 200，0x12C\t65535")
	if err != nil {
		t.Fatal(err)
	}
	want := []uint16{100, 200, 300, 65535}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %d, want %d", i, got[i], want[i])
		}
	}
	if _, err := parseRegList("  "); err == nil || !strings.Contains(err.Error(), "不能为空") {
		t.Errorf("empty list err = %v", err)
	}
	if _, err := parseRegList("1, abc"); err == nil || !strings.Contains(err.Error(), "第 2 个") {
		t.Errorf("bad value err = %v", err)
	}
	if _, err := parseRegList("70000"); err == nil {
		t.Error("value > 65535 should fail")
	}
	tooMany := strings.TrimSpace(strings.Repeat("1 ", 124))
	if _, err := parseRegList(tooMany); err == nil || !strings.Contains(err.Error(), "最多 123") {
		t.Errorf("too many err = %v", err)
	}
}

func TestParseCoilList(t *testing.T) {
	got, err := parseCoilList("1,0，1 1;0")
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, false, true, true, false}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if _, err := parseCoilList(""); err == nil || !strings.Contains(err.Error(), "不能为空") {
		t.Errorf("empty coils err = %v", err)
	}
	if _, err := parseCoilList("1, 2"); err == nil || !strings.Contains(err.Error(), "第 2 个") {
		t.Errorf("bad coil err = %v", err)
	}
	tooMany := strings.TrimSpace(strings.Repeat("1 ", 1961))
	if _, err := parseCoilList(tooMany); err == nil || !strings.Contains(err.Error(), "最多 1960") {
		t.Errorf("too many coils err = %v", err)
	}
}

// TestModbusMasterMultiWriteUI drives the master page's multi-write paths
// against a loopback TCP slave and checks controls at the 1180x740 minimum.
func TestModbusMasterMultiWriteUI(t *testing.T) {
	bank := modbus.NewBank(20)
	slave, err := modbus.StartTCPSlave("127.0.0.1:0", bank)
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer slave.Close()

	a := newApp()
	tt := ui.NewTester(a.view, 1180, 740)
	p := a.modbusTCP
	a.page = "modbustcp"
	tt.Frame()
	for _, label := range []string{"写多寄存器 (16)", "写多线圈 (15)"} {
		if !tt.HasText(label) {
			t.Fatalf("master page missing %q", label)
		}
	}
	p.tcpAddr = slave.Addr()
	p.connect(a)
	defer p.disconnect(a)
	if p.current() == nil {
		t.Fatalf("connect failed: %s", p.lastErr)
	}

	// FC16: three holding registers.
	p.mwAddr = "2"
	p.mwRegs = "10, 0x14, 30"
	p.writeMultiRegisters(a)
	_, _, holding, _ := bank.Snapshot()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, _, holding, _ = bank.Snapshot()
		if holding[2] == 10 && holding[3] == 20 && holding[4] == 30 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if holding[2] != 10 || holding[3] != 20 || holding[4] != 30 {
		t.Fatalf("holding after FC16 = %v (err %q)", holding[:6], p.lastErr)
	}
	tt.Frame()
	if !tt.HasText("写多个保持寄存器 (16) 起始 2 数量 3（2~4）") {
		t.Errorf("results title missing; lastErr=%q texts=%q", p.lastErr, tt.Texts())
	}
	if p.resultsTitle != "写多个保持寄存器 (16) 起始 2 数量 3（2~4）" {
		t.Errorf("resultsTitle = %q", p.resultsTitle)
	}

	// FC15: four coils.
	p.mwAddr = "6"
	p.mwBits = "1, 0, 1, 1"
	p.writeMultiCoils(a)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		coils, _, _, _ := bank.Snapshot()
		if coils[6] && !coils[7] && coils[8] && coils[9] {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	coils, _, _, _ := bank.Snapshot()
	if !coils[6] || coils[7] || !coils[8] || !coils[9] {
		t.Fatalf("coils after FC15 = %v (err %q)", coils[4:12], p.lastErr)
	}
	if p.resultsTitle != "写多个线圈 (15) 起始 6 数量 4（6~9）" {
		t.Errorf("resultsTitle = %q", p.resultsTitle)
	}
	tt.Frame()
	if !tt.HasText("写多个线圈 (15) 起始 6 数量 4（6~9）") {
		t.Errorf("coil results title missing; lastErr=%q", p.lastErr)
	}

	// Invalid inputs produce readable errors and leave the bank untouched.
	for _, tc := range []struct {
		name string
		run  func()
		want string
	}{
		{"empty regs", func() { p.mwAddr, p.mwRegs = "0", ""; p.writeMultiRegisters(a) }, "不能为空"},
		{"bad reg", func() { p.mwAddr, p.mwRegs = "0", "1, x"; p.writeMultiRegisters(a) }, "第 2 个"},
		{"too many regs", func() { p.mwAddr, p.mwRegs = "0", strings.Repeat("1,", 124); p.writeMultiRegisters(a) }, "最多 123"},
		{"reg addr overflow", func() { p.mwAddr, p.mwRegs = "65535", "1, 2"; p.writeMultiRegisters(a) }, "地址越界"},
		{"empty coils", func() { p.mwAddr, p.mwBits = "0", " "; p.writeMultiCoils(a) }, "不能为空"},
		{"bad coil", func() { p.mwAddr, p.mwBits = "0", "1, 2"; p.writeMultiCoils(a) }, "第 2 个"},
		{"too many coils", func() { p.mwAddr, p.mwBits = "0", strings.Repeat("1 ", 1961); p.writeMultiCoils(a) }, "最多 1960"},
		{"coil addr overflow", func() { p.mwAddr, p.mwBits = "65535", "1, 1"; p.writeMultiCoils(a) }, "地址越界"},
		{"bad addr", func() { p.mwAddr, p.mwRegs = "zz", "1"; p.writeMultiRegisters(a) }, "批量起始地址"},
	} {
		p.setErr("")
		tc.run()
		if p.lastErr == "" || !strings.Contains(p.lastErr, tc.want) {
			t.Errorf("%s: lastErr = %q, want contains %q", tc.name, p.lastErr, tc.want)
		}
		tt.Frame()
		if !tt.HasText(p.lastErr) {
			t.Errorf("%s: error %q not visible in the view", tc.name, p.lastErr)
		}
	}

	// Out-of-bank write returns the slave's Modbus exception text.
	p.setErr("")
	p.mwAddr, p.mwRegs = "18", "1, 2, 3"
	p.writeMultiRegisters(a)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		msg := p.lastErr
		p.mu.Unlock()
		if msg != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(p.lastErr, "非法数据地址") {
		t.Errorf("out-of-bank err = %q", p.lastErr)
	}
	// Frames logged should contain 0x10 and 0x0F function codes.
	p.mu.Lock()
	logs := strings.Join(p.logs, "\n")
	p.mu.Unlock()
	if !strings.Contains(logs, "TX  00 01") || !strings.Contains(logs, "10 00 02 00 03") {
		t.Errorf("log missing FC16 frame: %s", logs)
	}
	if !strings.Contains(logs, "0F 00 06 00 04") {
		t.Errorf("log missing FC15 frame: %s", logs)
	}
}
