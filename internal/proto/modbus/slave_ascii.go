package modbus

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// slavePort is the small slice of serial.Port the ASCII slave needs, so
// the frame loop can be tested with an in-memory loopback port.
type slavePort interface {
	serialLink
	Close() error
}

// ASCIISlave is a Modbus ASCII slave (simulator) on a serial port.
type ASCIISlave struct {
	bank *Bank
	link slavePort
	unit byte
	desc string
	poll time.Duration

	mu     sync.Mutex
	closed bool
	done   chan struct{}
	wg     sync.WaitGroup
	wmu    sync.Mutex

	// OnFrame sees every complete ASCII line received and sent, including
	// the trailing CRLF (printable text frames such as ":010300000002FA\r\n").
	OnFrame func(dir string, frame []byte)
	// OnRequest is told about each handled request or discarded frame in one line.
	OnRequest func(line string)
}

// StartASCIISlave opens the serial port with the same line settings as RTU
// and answers Modbus ASCII requests addressed to cfg.Unit (0 answers every
// address). Requests are collected until LF, decoded by DecodeASCII and
// answered by EncodeASCII after Bank.HandlePDU.
func StartASCIISlave(cfg RTUConfig, bank *Bank) (*ASCIISlave, error) {
	if bank == nil {
		bank = NewBank(100)
	}
	cfg, err := normalizeSerialConfig(cfg)
	if err != nil {
		return nil, err
	}
	port, err := openSerialPort(cfg)
	if err != nil {
		return nil, err
	}
	return startASCIISlaveOn(port, cfg.Unit, serialDesc(cfg)+" ASCII", bank), nil
}

// startASCIISlaveOn wraps an already open serial port so the ASCII slave
// loop can be unit-tested with an in-memory loopback port.
func startASCIISlaveOn(port slavePort, unit byte, desc string, bank *Bank) *ASCIISlave {
	if bank == nil {
		bank = NewBank(100)
	}
	s := &ASCIISlave{
		bank: bank,
		link: port,
		unit: unit,
		desc: desc,
		poll: 20 * time.Millisecond,
		done: make(chan struct{}),
	}
	s.wg.Add(1)
	go s.loop()
	return s
}

// Desc renders the serial line settings, e.g. "COM3 @9600 8N1 ASCII".
func (s *ASCIISlave) Desc() string { return s.desc }

func (s *ASCIISlave) emit(dir string, frame []byte) {
	if s.OnFrame != nil {
		cp := make([]byte, len(frame))
		copy(cp, frame)
		s.OnFrame(dir, cp)
	}
}

func (s *ASCIISlave) logf(format string, args ...any) {
	if s.OnRequest != nil {
		s.OnRequest(fmt.Sprintf(format, args...))
	}
}

func (s *ASCIISlave) loop() {
	defer s.wg.Done()
	limit := ASCIIFrameLen(ASCIIMaxPDU)
	buf := make([]byte, 0, limit)
	tmp := make([]byte, 128)
	for {
		select {
		case <-s.done:
			return
		default:
		}
		_ = s.link.SetReadTimeout(s.poll)
		n, err := s.link.Read(tmp)
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			if errors.Is(err, io.EOF) {
				return
			}
			continue
		}
		if n == 0 {
			// A silent gap with a partial line means the frame ended
			// without LF; drop it with a readable reason.
			if len(buf) > 0 {
				s.logf("丢弃不完整 ASCII 帧：%d 字节后超时未收到帧结束符 LF", len(buf))
				buf = buf[:0]
			}
			continue
		}
		for _, b := range tmp[:n] {
			if b == '\n' {
				if len(buf) == 0 {
					continue
				}
				buf = append(buf, b)
				line := make([]byte, len(buf))
				copy(line, buf)
				buf = buf[:0]
				s.handleLine(line)
				continue
			}
			if len(buf) == 0 && b == '\r' {
				continue // stray CR between frames
			}
			buf = append(buf, b)
			// A valid frame carries at most limit bytes including the LF,
			// so limit bytes without LF can never become a valid frame.
			if len(buf) >= limit {
				s.logf("丢弃超长 ASCII 帧：达到 %d 字节仍未出现帧结束符 LF", limit)
				buf = buf[:0]
			}
		}
	}
}

func (s *ASCIISlave) handleLine(line []byte) {
	s.emit("RX", line)
	unit, pdu, err := DecodeASCII(line)
	if err != nil {
		s.logf("丢弃无效 ASCII 帧: %s", err.Error())
		return
	}
	if s.unit != 0 && unit != s.unit {
		return // not for us
	}
	respPDU := s.bank.HandlePDU(unit, pdu)
	out, err := EncodeASCII(unit, respPDU)
	if err != nil {
		s.logf("ASCII 应答编码失败: %s", err.Error())
		return
	}
	s.emit("TX", out)
	s.wmu.Lock()
	_, werr := s.link.Write(out)
	s.wmu.Unlock()
	if werr != nil {
		s.logf("串口写入失败: %v", werr)
		return
	}
	s.logf("从站#%d ← %s  应答: %s", unit, DescribePDU(pdu), DescribePDU(respPDU))
}

// Close closes the serial port and stops the loop. It is safe to call twice.
func (s *ASCIISlave) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.done)
	s.mu.Unlock()
	err := s.link.Close()
	s.wg.Wait()
	if err != nil && errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
