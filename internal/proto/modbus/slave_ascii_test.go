package modbus

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"
)

// pipeEnd is one end of an in-memory serial cable. Write pushes bytes into
// the peer's read queue; Read returns queued bytes or (0, nil) when empty,
// like a read timeout on a real port.
type pipeEnd struct {
	mu     sync.Mutex
	peer   *pipeEnd
	rx     []byte
	writes [][]byte
	closed bool
}

func newPipePair() (*pipeEnd, *pipeEnd) {
	a, b := &pipeEnd{}, &pipeEnd{}
	a.peer, b.peer = b, a
	return a, b
}

func (p *pipeEnd) SetReadTimeout(time.Duration) error { return nil }
func (p *pipeEnd) SetMode(*serial.Mode) error         { return nil }
func (p *pipeEnd) Drain() error                       { return nil }
func (p *pipeEnd) SetDTR(bool) error                  { return nil }
func (p *pipeEnd) SetRTS(bool) error                  { return nil }
func (p *pipeEnd) ResetOutputBuffer() error           { return nil }
func (p *pipeEnd) Break(time.Duration) error          { return nil }
func (p *pipeEnd) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return &serial.ModemStatusBits{}, nil
}

func (p *pipeEnd) ResetInputBuffer() error {
	p.mu.Lock()
	p.rx = nil
	p.mu.Unlock()
	return nil
}

func (p *pipeEnd) Write(b []byte) (int, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, errors.New("端口已关闭")
	}
	cp := append([]byte(nil), b...)
	p.writes = append(p.writes, cp)
	p.mu.Unlock()
	p.peer.mu.Lock()
	if !p.peer.closed {
		p.peer.rx = append(p.peer.rx, cp...)
	}
	p.peer.mu.Unlock()
	return len(b), nil
}

func (p *pipeEnd) Read(b []byte) (int, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, io.EOF
	}
	if len(p.rx) == 0 {
		p.mu.Unlock()
		time.Sleep(200 * time.Microsecond)
		return 0, nil
	}
	n := copy(b, p.rx)
	p.rx = p.rx[n:]
	p.mu.Unlock()
	return n, nil
}

func (p *pipeEnd) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	return nil
}

func (p *pipeEnd) queueLen() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.rx)
}

func (p *pipeEnd) writeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.writes)
}

// slaveLog collects OnRequest and OnFrame callbacks from an ASCII slave.
type slaveLog struct {
	mu     sync.Mutex
	lines  []string
	frames []string
	dirs   []string
}

func (l *slaveLog) attach(s *ASCIISlave) {
	s.OnRequest = func(line string) {
		l.mu.Lock()
		l.lines = append(l.lines, line)
		l.mu.Unlock()
	}
	s.OnFrame = func(dir string, frame []byte) {
		l.mu.Lock()
		l.dirs = append(l.dirs, dir)
		l.frames = append(l.frames, string(frame))
		l.mu.Unlock()
	}
}

func (l *slaveLog) waitFor(t *testing.T, substr string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		l.mu.Lock()
		for _, line := range l.lines {
			if strings.Contains(line, substr) {
				l.mu.Unlock()
				return line
			}
		}
		l.mu.Unlock()
		if time.Now().After(deadline) {
			l.mu.Lock()
			got := append([]string(nil), l.lines...)
			l.mu.Unlock()
			t.Fatalf("log did not contain %q; got %q", substr, got)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (l *slaveLog) snapshot() (lines, dirs, frames []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...), append([]string(nil), l.dirs...), append([]string(nil), l.frames...)
}

// TestASCIISlaveMasterLoopback wires an ASCII master to an ASCII slave
// through an in-memory serial cable and runs every supported function code.
func TestASCIISlaveMasterLoopback(t *testing.T) {
	masterEnd, slaveEnd := newPipePair()
	bank := NewBank(100)
	bank.SetHolding(0, 0x1234)
	bank.SetHolding(1, 0xABCD)
	slave := startASCIISlaveOn(slaveEnd, 5, "COM9 @9600 8N1 ASCII", bank)
	lg := &slaveLog{}
	lg.attach(slave)
	defer func() {
		if err := slave.Close(); err != nil {
			t.Errorf("slave.Close: %v", err)
		}
	}()
	if slave.Desc() != "COM9 @9600 8N1 ASCII" {
		t.Fatalf("Desc = %q", slave.Desc())
	}

	m := &Master{kind: "ascii", unit: 5, timeout: 600 * time.Millisecond, port: masterEnd, desc: "COM9 @9600 8N1 ASCII"}

	// FC03 read holding registers (two registers at address 0).
	regs, err := m.ReadHoldingRegisters(0, 2)
	if err != nil {
		t.Fatalf("ReadHoldingRegisters: %v", err)
	}
	if len(regs) != 2 || regs[0] != 0x1234 || regs[1] != 0xABCD {
		t.Fatalf("holding = %04X, want 1234 ABCD", regs)
	}
	lg.waitFor(t, "从站#5 ← 读保持寄存器")
	// The response on the wire is the exact ASCII frame with valid LRC.
	slaveEnd.mu.Lock()
	txFrame := string(slaveEnd.writes[len(slaveEnd.writes)-1])
	slaveEnd.mu.Unlock()
	if txFrame != ":0503041234ABCD36\r\n" {
		t.Fatalf("slave reply frame = %q, want :0503041234ABCD36\\r\\n", txFrame)
	}

	// FC04 read input registers (NewBank fills input[i] = i).
	in, err := m.ReadInputRegisters(3, 2)
	if err != nil {
		t.Fatalf("ReadInputRegisters: %v", err)
	}
	if len(in) != 2 || in[0] != 3 || in[1] != 4 {
		t.Fatalf("input = %v, want [3 4]", in)
	}

	// FC06 write single register.
	if err := m.WriteSingleRegister(10, 4321); err != nil {
		t.Fatalf("WriteSingleRegister: %v", err)
	}
	// FC16 write multiple registers.
	if err := m.WriteMultipleRegisters(20, []uint16{7, 8, 9}); err != nil {
		t.Fatalf("WriteMultipleRegisters: %v", err)
	}
	// FC05 write single coil.
	if err := m.WriteSingleCoil(2, true); err != nil {
		t.Fatalf("WriteSingleCoil: %v", err)
	}
	// FC15 write multiple coils.
	if err := m.WriteMultipleCoils(5, []bool{true, false, true, true}); err != nil {
		t.Fatalf("WriteMultipleCoils: %v", err)
	}
	// FC01/FC02 read back coils (written at 5..8) and discrete inputs.
	coils, err := m.ReadCoils(5, 4)
	if err != nil {
		t.Fatalf("ReadCoils: %v", err)
	}
	wantCoils := []bool{true, false, true, true}
	for i := range wantCoils {
		if coils[i] != wantCoils[i] {
			t.Fatalf("coils = %v, want %v", coils, wantCoils)
		}
	}
	discrete, err := m.ReadDiscreteInputs(0, 2)
	if err != nil || len(discrete) != 2 {
		t.Fatalf("ReadDiscreteInputs = %v, %v", discrete, err)
	}

	_, _, holding, _ := bank.Snapshot()
	if holding[10] != 4321 || holding[20] != 7 || holding[21] != 8 || holding[22] != 9 {
		t.Fatalf("holding[10]=%d [20..22]=%v", holding[10], holding[20:23])
	}

	// Every request/response pair was surfaced as RX/TX printable text and
	// the LRC of every TX frame is valid.
	lines, dirs, frames := lg.snapshot()
	if len(dirs) != 16 || len(frames) != 16 {
		t.Fatalf("frames = %d (dirs %v), want 16", len(frames), dirs)
	}
	for i := 0; i < len(dirs); i += 2 {
		if dirs[i] != "RX" || dirs[i+1] != "TX" {
			t.Fatalf("dirs[%d..%d] = %v", i, i+1, dirs[i:i+2])
		}
		if !strings.HasPrefix(frames[i], ":") || !strings.HasSuffix(frames[i], "\r\n") {
			t.Errorf("RX frame %q is not an ASCII line", frames[i])
		}
		if _, _, err := DecodeASCII([]byte(frames[i+1])); err != nil {
			t.Errorf("TX frame %q failed DecodeASCII: %v", frames[i+1], err)
		}
	}
	if len(lines) < 7 {
		t.Errorf("request log lines = %d, want >= 7", len(lines))
	}
}

// TestASCIISlaveWildcardUnit checks that unit 0 answers requests for any
// slave address and echoes the requester's address.
func TestASCIISlaveWildcardUnit(t *testing.T) {
	masterEnd, slaveEnd := newPipePair()
	slave := startASCIISlaveOn(slaveEnd, 0, "COM4 @9600 8N1 ASCII", NewBank(20))
	lg := &slaveLog{}
	lg.attach(slave)
	defer slave.Close()

	m := &Master{kind: "ascii", unit: 9, timeout: 600 * time.Millisecond, port: masterEnd}
	if _, err := m.ReadHoldingRegisters(0, 1); err != nil {
		t.Fatalf("ReadHoldingRegisters via wildcard slave: %v", err)
	}
	lg.waitFor(t, "从站#9 ← 读保持寄存器")
	if len(slaveEnd.writes) != 1 || !bytes.HasPrefix(slaveEnd.writes[0], []byte(":09")) {
		t.Fatalf("reply = %q, want :09...", slaveEnd.writes)
	}
}

// TestASCIISlaveInvalidFrames feeds malformed and foreign frames to the
// slave: each one is logged in Chinese and never answered.
func TestASCIISlaveInvalidFrames(t *testing.T) {
	masterEnd, slaveEnd := newPipePair()
	slave := startASCIISlaveOn(slaveEnd, 5, "COM9 @9600 8N1 ASCII", NewBank(20))
	lg := &slaveLog{}
	lg.attach(slave)
	defer slave.Close()

	send := func(raw string) {
		if _, err := masterEnd.Write([]byte(raw)); err != nil {
			t.Fatalf("write %q: %v", raw, err)
		}
	}

	// LRC mismatch: the standard FC03 frame with a wrong trailing LRC.
	send(":050300000002FB\r\n")
	lg.waitFor(t, "LRC 校验失败")

	// Odd number of hex digits.
	send(":05030000000\r\n")
	lg.waitFor(t, "十六进制字符数为奇数")

	// Illegal hex digit.
	send(":05GG\r\n")
	lg.waitFor(t, "不是合法十六进制字符")

	// Missing ':'.
	send("050300000002FA\r\n")
	lg.waitFor(t, "缺少起始符")

	// Frame too short after decoding.
	send(":0503\r\n")
	lg.waitFor(t, "ASCII 帧过短")

	// Overlong line without LF: dropped as soon as 513 bytes accumulate
	// (':' plus 512 hex characters).
	send(":" + strings.Repeat("A", ASCIIFrameLen(ASCIIMaxPDU)-1))
	lg.waitFor(t, "丢弃超长 ASCII 帧")
	send("\r\n")
	time.Sleep(30 * time.Millisecond)

	// Partial line followed by silence.
	send(":050300")
	lg.waitFor(t, "丢弃不完整 ASCII 帧")

	// Valid frame for another slave address (LRC is correct): silent.
	before, _, _ := lg.snapshot()
	send(":090300000001F3\r\n")
	time.Sleep(80 * time.Millisecond)
	lines, _, _ := lg.snapshot()
	if len(lines) != len(before) {
		t.Fatalf("foreign frame produced log lines: %q", lines[len(before):])
	}
	if n := masterEnd.queueLen(); n != 0 {
		t.Fatalf("slave answered invalid/foreign frames with %d bytes", n)
	}
	if n := slaveEnd.writeCount(); n != 0 {
		t.Fatalf("slave wrote %d times to an invalid/foreign frame", n)
	}
}

// TestASCIISlaveCloseTwice verifies Close is idempotent and stops the loop.
func TestASCIISlaveCloseTwice(t *testing.T) {
	_, slaveEnd := newPipePair()
	slave := startASCIISlaveOn(slaveEnd, 1, "COM1 @9600 8N1 ASCII", nil)
	if err := slave.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := slave.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	// The loop goroutine exits, so writing to the closed peer end fails.
	if _, err := slaveEnd.Write(nil); err == nil {
		t.Error("slave port still open after Close")
	}
}

func TestStartASCIISlaveValidation(t *testing.T) {
	if _, err := StartASCIISlave(RTUConfig{Port: "  ", Baud: 9600}, nil); err == nil || !strings.Contains(err.Error(), "串口号不能为空") {
		t.Errorf("empty port err = %v", err)
	}
	if _, err := StartASCIISlave(RTUConfig{Port: "COM3", Baud: 0}, nil); err == nil || !strings.Contains(err.Error(), "波特率无效") {
		t.Errorf("zero baud err = %v", err)
	}
	if _, err := StartASCIISlave(RTUConfig{Port: "ENGTOOL_NO_SUCH_PORT", Baud: 9600}, nil); err == nil || !strings.Contains(err.Error(), "打开串口") {
		t.Errorf("missing port err = %v", err)
	}
}
