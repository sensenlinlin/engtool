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

// fakeSerial is an in-memory serial.Port. Write feeds the request to reply
// (when set) and queues the returned bytes as the bytes to be read back;
// Read returns (0, nil) when the queue is empty, like a read timeout.
type fakeSerial struct {
	mu       sync.Mutex
	rx       []byte
	writes   [][]byte
	reply    func(req []byte) []byte
	closed   bool
	writeErr error
	readErr  error
}

func (f *fakeSerial) SetMode(*serial.Mode) error { return nil }
func (f *fakeSerial) Drain() error               { return nil }
func (f *fakeSerial) SetDTR(bool) error          { return nil }
func (f *fakeSerial) SetRTS(bool) error          { return nil }
func (f *fakeSerial) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return &serial.ModemStatusBits{}, nil
}
func (f *fakeSerial) SetReadTimeout(time.Duration) error { return nil }
func (f *fakeSerial) ResetOutputBuffer() error           { return nil }
func (f *fakeSerial) Break(time.Duration) error          { return nil }
func (f *fakeSerial) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}
func (f *fakeSerial) ResetInputBuffer() error {
	f.mu.Lock()
	f.rx = nil
	f.mu.Unlock()
	return nil
}
func (f *fakeSerial) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	f.writes = append(f.writes, append([]byte(nil), p...))
	if f.reply != nil {
		f.rx = append(f.rx, f.reply(append([]byte(nil), p...))...)
	}
	return len(p), nil
}
func (f *fakeSerial) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return 0, f.readErr
	}
	if len(f.rx) == 0 {
		if f.closed {
			return 0, io.EOF
		}
		return 0, nil
	}
	n := copy(p, f.rx)
	f.rx = f.rx[n:]
	return n, nil
}

// asciiSlave answers ASCII requests for unit from bank, like a real slave.
func asciiSlave(unit byte, bank *Bank) func(req []byte) []byte {
	return func(req []byte) []byte {
		u, pdu, err := DecodeASCII(req)
		if err != nil || u != unit {
			return nil
		}
		resp, err := EncodeASCII(unit, bank.HandlePDU(unit, pdu))
		if err != nil {
			return nil
		}
		return resp
	}
}

func newFakeASCIIMaster(unit byte, timeout time.Duration, f *fakeSerial) *Master {
	return &Master{kind: "ascii", unit: unit, timeout: timeout, port: f, desc: "COM3 @9600 8N1 ASCII"}
}

func TestMasterASCIIReadHoldingRegisters(t *testing.T) {
	bank := NewBank(10)
	bank.SetHolding(0, 0x1234)
	bank.SetHolding(1, 0xABCD)
	f := &fakeSerial{reply: asciiSlave(1, bank)}
	m := newFakeASCIIMaster(1, 300*time.Millisecond, f)
	if m.Kind() != "ascii" || !strings.HasSuffix(m.Desc(), "ASCII") {
		t.Fatalf("Kind/Desc = %q/%q", m.Kind(), m.Desc())
	}
	var dirs []string
	var frames [][]byte
	m.OnFrame = func(dir string, frame []byte) {
		dirs = append(dirs, dir)
		frames = append(frames, frame)
	}
	regs, err := m.ReadHoldingRegisters(0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if regs[0] != 0x1234 || regs[1] != 0xABCD {
		t.Fatalf("regs = %04X, want 1234 ABCD", regs)
	}
	if len(f.writes) != 1 {
		t.Fatalf("writes = %d, want 1", len(f.writes))
	}
	req := f.writes[0]
	if req[0] != ':' || !bytes.HasSuffix(req, []byte("\r\n")) {
		t.Fatalf("request frame = %q, want ':' ... CRLF", req)
	}
	if string(req) != ":010300000002FA\r\n" {
		t.Fatalf("request = %q, want :010300000002FA\\r\\n", req)
	}
	if len(dirs) != 2 || dirs[0] != "TX" || dirs[1] != "RX" {
		t.Fatalf("frame dirs = %v, want [TX RX]", dirs)
	}
	// The RX frame handed to the UI is the printable ASCII line itself.
	wantResp := ":0103041234ABCD3A\r\n"
	if string(frames[1]) != wantResp {
		t.Fatalf("RX frame = %q, want %q", frames[1], wantResp)
	}
}

func TestMasterASCIIException(t *testing.T) {
	f := &fakeSerial{reply: func(req []byte) []byte {
		frame, _ := EncodeASCII(1, []byte{0x83, 0x02})
		return frame
	}}
	m := newFakeASCIIMaster(1, 300*time.Millisecond, f)
	_, err := m.ReadHoldingRegisters(0, 2)
	var ex *ExceptionError
	if !errors.As(err, &ex) {
		t.Fatalf("err = %v (%T), want *ExceptionError", err, err)
	}
	if ex.FC != 3 || ex.Code != 2 {
		t.Errorf("exception = FC %d code %d, want FC 3 code 2", ex.FC, ex.Code)
	}
	if !strings.Contains(ex.Error(), "非法数据地址") {
		t.Errorf("exception text = %q", ex.Error())
	}
}

func TestMasterASCIIWriteMultiRegisters(t *testing.T) {
	bank := NewBank(10)
	f := &fakeSerial{reply: asciiSlave(3, bank)}
	m := newFakeASCIIMaster(3, 300*time.Millisecond, f)
	if err := m.WriteMultipleRegisters(2, []uint16{7, 8}); err != nil {
		t.Fatal(err)
	}
	b, _, holding, _ := bank.Snapshot()
	_ = b
	if holding[2] != 7 || holding[3] != 8 {
		t.Fatalf("holding = %v", holding[:5])
	}
	// Unit 3, FC16, addr 2, qty 2, byte count 4, values 0007 0008.
	u, pdu, err := DecodeASCII(f.writes[0])
	if err != nil || u != 3 {
		t.Fatalf("decode request: unit=%d err=%v", u, err)
	}
	want := []byte{0x10, 0x00, 0x02, 0x00, 0x02, 0x04, 0x00, 0x07, 0x00, 0x08}
	if !bytes.Equal(pdu, want) {
		t.Fatalf("request PDU = % X, want % X", pdu, want)
	}
}

func TestMasterASCIIErrors(t *testing.T) {
	replyOK := func() []byte { b, _ := EncodeASCII(1, []byte{0x03, 0x02, 0x00, 0x2A}); return b }
	cases := []struct {
		name    string
		timeout time.Duration
		serial  *fakeSerial
		want    string
	}{
		{"unit mismatch", 300 * time.Millisecond, &fakeSerial{reply: func([]byte) []byte {
			b, _ := EncodeASCII(2, []byte{0x03, 0x02, 0x00, 0x2A})
			return b
		}}, "响应从站地址 2 与请求 1 不一致"},
		{"bad lrc", 300 * time.Millisecond, &fakeSerial{reply: func([]byte) []byte {
			b := replyOK()
			return append(b[:len(b)-4], '0', '0', 0x0D, 0x0A)
		}}, "LRC 校验失败"},
		{"missing colon", 300 * time.Millisecond, &fakeSerial{reply: func([]byte) []byte {
			return []byte("010302000 2FA\r\n")
		}}, "缺少起始符"},
		{"silent timeout", 40 * time.Millisecond, &fakeSerial{}, "等待响应超时"},
		{"no line end", 40 * time.Millisecond, &fakeSerial{reply: func([]byte) []byte {
			return []byte(":010302002A")
		}}, "ASCII 响应超时"},
		{"write failure", 300 * time.Millisecond, &fakeSerial{writeErr: errors.New("port gone")}, "串口写入失败"},
		{"read failure", 300 * time.Millisecond, &fakeSerial{readErr: errors.New("io broken")}, "串口读取失败"},
		{"closed mid frame", 300 * time.Millisecond, &fakeSerial{reply: func([]byte) []byte {
			b := replyOK()
			return b[:len(b)-2]
		}}, "ASCII 响应在帧结束符 LF 前中断"},
		{"too long", 300 * time.Millisecond, &fakeSerial{reply: func([]byte) []byte {
			return []byte(":" + strings.Repeat("A", 600) + "\r\n")
		}}, "ASCII 响应帧过长"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "closed mid frame" {
				f := tc.serial
				m := newFakeASCIIMaster(1, tc.timeout, f)
				// Close after the reply has been written, before the LF.
				orig := f.reply
				f.reply = func(req []byte) []byte {
					out := orig(req)
					f.closed = true
					return out
				}
				_, err := m.Exchange([]byte{0x03, 0x00, 0x00, 0x00, 0x01})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want contains %q", err, tc.want)
				}
				return
			}
			m := newFakeASCIIMaster(1, tc.timeout, tc.serial)
			_, err := m.Exchange([]byte{0x03, 0x00, 0x00, 0x00, 0x01})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want contains %q", err, tc.want)
			}
		})
	}
}

func TestMasterASCIIClosedPort(t *testing.T) {
	m := &Master{kind: "ascii", unit: 1, timeout: 100 * time.Millisecond}
	if _, err := m.Exchange([]byte{0x03, 0x00, 0x00, 0x00, 0x01}); err == nil || !strings.Contains(err.Error(), "串口未打开") {
		t.Fatalf("err = %v, want 串口未打开", err)
	}
}

func TestOpenASCIIValidation(t *testing.T) {
	if _, err := OpenASCII(RTUConfig{Port: "  ", Baud: 9600}); err == nil || !strings.Contains(err.Error(), "串口号不能为空") {
		t.Errorf("empty port err = %v", err)
	}
	if _, err := OpenASCII(RTUConfig{Port: "COM3", Baud: 0}); err == nil || !strings.Contains(err.Error(), "波特率无效") {
		t.Errorf("zero baud err = %v", err)
	}
	if _, err := OpenASCII(RTUConfig{Port: "ENGTOOL_NO_SUCH_PORT", Baud: 9600}); err == nil || !strings.Contains(err.Error(), "打开串口") {
		t.Errorf("missing port err = %v", err)
	}
}
