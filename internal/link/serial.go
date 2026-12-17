package link

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

// SerialConfig describes a COM port.
type SerialConfig struct {
	Port     string `json:"port"`
	Baud     int    `json:"baud"`
	DataBits int    `json:"dataBits"` // 5..8, 0 means 8
	Parity   string `json:"parity"`   // none, even, odd, mark, space; "" means none
	StopBits int    `json:"stopBits"` // 1 or 2
}

// Normalize fills defaults and returns the effective config.
func (c SerialConfig) Normalize() SerialConfig {
	if c.DataBits == 0 {
		c.DataBits = 8
	}
	if c.StopBits == 0 {
		c.StopBits = 1
	}
	if c.Parity == "" {
		c.Parity = "none"
	}
	return c
}

func (c SerialConfig) Validate() error {
	c = c.Normalize()
	if strings.TrimSpace(c.Port) == "" {
		return fmt.Errorf("串口号不能为空，例如 COM3")
	}
	if c.Baud <= 0 {
		return fmt.Errorf("波特率无效: %d", c.Baud)
	}
	if c.DataBits < 5 || c.DataBits > 8 {
		return fmt.Errorf("数据位必须是 5~8: %d", c.DataBits)
	}
	switch c.StopBits {
	case 1, 2:
	default:
		return fmt.Errorf("停止位必须是 1 或 2: %d", c.StopBits)
	}
	switch c.Parity {
	case "none", "even", "odd", "mark", "space":
	default:
		return fmt.Errorf("校验位无效: %s", c.Parity)
	}
	return nil
}

// Serial is a serial port as a Link. A Read that times out returns (0, nil).
type Serial struct {
	cfg   SerialConfig
	mu    sync.Mutex
	port  serial.Port
	state State
}

// NewSerial validates cfg and returns a closed link.
func NewSerial(cfg SerialConfig) (*Serial, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Serial{cfg: cfg, state: StateClosed}, nil
}

func (s *Serial) Name() string { return "串口 " + s.cfg.Port }

func (s *Serial) Open(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.port != nil {
		return nil
	}
	s.state = StateConnecting
	mode := &serial.Mode{
		BaudRate: s.cfg.Baud,
		DataBits: s.cfg.DataBits,
		StopBits: serial.OneStopBit,
		Parity:   parity(s.cfg.Parity),
	}
	if s.cfg.StopBits == 2 {
		mode.StopBits = serial.TwoStopBits
	}
	p, err := serial.Open(s.cfg.Port, mode)
	if err != nil {
		s.state = StateError
		return fmt.Errorf("打开串口 %s 失败: %w", s.cfg.Port, err)
	}
	// A read timeout lets the session's reader notice a closed link and
	// gives the UI a heartbeat of activity instead of blocking forever.
	_ = p.SetReadTimeout(100 * time.Millisecond)
	_ = p.ResetInputBuffer()
	_ = p.ResetOutputBuffer()
	s.port = p
	s.state = StateOnline
	return nil
}

func parity(p string) serial.Parity {
	switch p {
	case "even":
		return serial.EvenParity
	case "odd":
		return serial.OddParity
	case "mark":
		return serial.MarkParity
	case "space":
		return serial.SpaceParity
	default:
		return serial.NoParity
	}
}

func (s *Serial) current() serial.Port {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

func (s *Serial) Read(p []byte) (int, error) {
	port := s.current()
	if port == nil {
		return 0, ErrNotConnected
	}
	n, err := port.Read(p)
	if err != nil && !isTimeout(err) {
		return n, err
	}
	return n, nil
}

func (s *Serial) Write(p []byte) (int, error) {
	port := s.current()
	if port == nil {
		return 0, ErrNotConnected
	}
	return port.Write(p)
}

func (s *Serial) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = StateClosed
	if s.port == nil {
		return nil
	}
	err := s.port.Close()
	s.port = nil
	return err
}

func (s *Serial) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Serial) LocalAddr() string  { return s.cfg.Port }
func (s *Serial) RemoteAddr() string { return s.cfg.Port + fmt.Sprintf(" @%d", s.cfg.Baud) }

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	// go.bug.st/serial has no exported timeout sentinel on every platform;
	// its ports return (0, nil) on timeout, and occasionally a wrapped
	// deadline error elsewhere. Treat known texts defensively.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline")
}

// SerialPorts lists the serial ports the OS reports, for a UI hint.
func SerialPorts() []string {
	ports, err := serial.GetPortsList()
	if err != nil {
		return nil
	}
	return ports
}
