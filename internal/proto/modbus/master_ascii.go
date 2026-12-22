package modbus

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.bug.st/serial"
)

// serialLink is the small slice of serial.Port the ASCII master needs, so
// the frame exchange can be unit-tested with an in-memory peer.
type serialLink interface {
	io.Reader
	io.Writer
	SetReadTimeout(t time.Duration) error
	ResetInputBuffer() error
}

// normalizeSerialConfig validates the serial line settings shared by RTU
// and ASCII and fills in the defaults (8 data bits, 1 stop bit, 1 s).
func normalizeSerialConfig(cfg RTUConfig) (RTUConfig, error) {
	if strings.TrimSpace(cfg.Port) == "" {
		return cfg, errors.New("串口号不能为空，例如 COM3")
	}
	if cfg.Baud <= 0 {
		return cfg, fmt.Errorf("波特率无效: %d", cfg.Baud)
	}
	if cfg.DataBits == 0 {
		cfg.DataBits = 8
	}
	if cfg.StopBits == 0 {
		cfg.StopBits = 1
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = time.Second
	}
	return cfg, nil
}

// serialDesc renders the human readable line settings, e.g. "COM3 @9600 8N1".
func serialDesc(cfg RTUConfig) string {
	return fmt.Sprintf("%s @%d %d%s%d", cfg.Port, cfg.Baud, cfg.DataBits, parityLetter(cfg.Parity), cfg.StopBits)
}

// openSerialPort opens cfg.Port with cfg's line settings and a 50 ms read
// timeout so callers can poll with their own deadline.
func openSerialPort(cfg RTUConfig) (serial.Port, error) {
	mode := &serial.Mode{BaudRate: cfg.Baud, DataBits: cfg.DataBits, StopBits: serial.OneStopBit, Parity: serial.NoParity}
	switch cfg.Parity {
	case "even":
		mode.Parity = serial.EvenParity
	case "odd":
		mode.Parity = serial.OddParity
	case "mark":
		mode.Parity = serial.MarkParity
	case "space":
		mode.Parity = serial.SpaceParity
	}
	if cfg.StopBits == 2 {
		mode.StopBits = serial.TwoStopBits
	}
	port, err := serial.Open(cfg.Port, mode)
	if err != nil {
		return nil, fmt.Errorf("打开串口 %s 失败: %w", cfg.Port, err)
	}
	_ = port.SetReadTimeout(50 * time.Millisecond)
	_ = port.ResetInputBuffer()
	return port, nil
}

// OpenASCII opens the serial port for Modbus ASCII. The serial line
// settings are the same as RTU (ASCII is usually 7E1 or 8N1, both
// selectable); the framing is ':' + hex(unit||pdu||LRC) + CRLF.
func OpenASCII(cfg RTUConfig) (*Master, error) {
	cfg, err := normalizeSerialConfig(cfg)
	if err != nil {
		return nil, err
	}
	port, err := openSerialPort(cfg)
	if err != nil {
		return nil, err
	}
	return &Master{
		kind:    "ascii",
		unit:    cfg.Unit,
		timeout: cfg.Timeout,
		port:    port,
		desc:    serialDesc(cfg) + " ASCII",
	}, nil
}

func (m *Master) exchangeASCII(pdu []byte) ([]byte, error) {
	if m.port == nil {
		return nil, errors.New("串口未打开")
	}
	return exchangeASCII(m.port, m.unit, m.timeout, pdu, m.emit)
}

// exchangeASCII sends one PDU as an ASCII frame and waits for the response
// line. It is shared by the real serial master and the in-memory tests.
func exchangeASCII(link serialLink, unit byte, timeout time.Duration, pdu []byte, emit func(dir string, frame []byte)) ([]byte, error) {
	if len(pdu) == 0 {
		return nil, errors.New("空请求")
	}
	req, err := EncodeASCII(unit, pdu)
	if err != nil {
		return nil, err
	}
	emit("TX", req)
	_ = link.ResetInputBuffer()
	if _, err := link.Write(req); err != nil {
		return nil, fmt.Errorf("串口写入失败: %w", err)
	}
	line, err := readASCIILine(link, timeout)
	if err != nil {
		return nil, err
	}
	emit("RX", line)
	gotUnit, resp, err := DecodeASCII(line)
	if err != nil {
		return nil, err
	}
	if gotUnit != unit {
		return nil, fmt.Errorf("响应从站地址 %d 与请求 %d 不一致", gotUnit, unit)
	}
	return resp, nil
}

// readASCIILine collects bytes until LF (inclusive) or the timeout expires.
// A response without LF before the deadline is reported as a timeout; no
// bytes at all yields the plain "no response" error.
func readASCIILine(link serialLink, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 0, 128)
	one := make([]byte, 1)
	maxFrame := ASCIIFrameLen(ASCIIMaxPDU)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if len(buf) > 0 {
				return nil, fmt.Errorf("ASCII 响应超时：收到 %d 字节但未出现帧结束符 LF", len(buf))
			}
			return nil, errors.New("等待响应超时")
		}
		rt := remaining
		if rt > 50*time.Millisecond {
			rt = 50 * time.Millisecond
		}
		_ = link.SetReadTimeout(rt)
		n, err := link.Read(one)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(buf) > 0 {
					return nil, fmt.Errorf("ASCII 响应在帧结束符 LF 前中断（收到 %d 字节）", len(buf))
				}
				return nil, errors.New("串口连接已关闭，未收到响应")
			}
			return nil, fmt.Errorf("串口读取失败: %w", err)
		}
		if n == 0 {
			continue
		}
		buf = append(buf, one[0])
		if one[0] == '\n' {
			return buf, nil
		}
		if len(buf) > maxFrame+2 {
			return nil, fmt.Errorf("ASCII 响应帧过长：超过 %d 字节仍未出现 LF", maxFrame)
		}
	}
}
