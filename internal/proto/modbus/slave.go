package modbus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"go.bug.st/serial"
)

// TCPSlave is a Modbus TCP slave (simulator) serving a Bank.
type TCPSlave struct {
	bank *Bank
	ln   net.Listener

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup

	// OnFrame sees every raw MBAP frame received and sent.
	OnFrame func(dir string, frame []byte)
	// OnRequest is told about each handled request in one line.
	OnRequest func(line string)
}

// StartTCPSlave listens on addr (e.g. "0.0.0.0:502" or "127.0.0.1:0").
func StartTCPSlave(addr string, bank *Bank) (*TCPSlave, error) {
	if bank == nil {
		bank = NewBank(100)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	s := &TCPSlave{bank: bank, ln: ln, conns: make(map[net.Conn]struct{})}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Addr is the bound address.
func (s *TCPSlave) Addr() string { return s.ln.Addr().String() }

func (s *TCPSlave) emit(dir string, frame []byte) {
	if s.OnFrame != nil {
		cp := make([]byte, len(frame))
		copy(cp, frame)
		s.OnFrame(dir, cp)
	}
}

func (s *TCPSlave) logf(format string, args ...any) {
	if s.OnRequest != nil {
		s.OnRequest(fmt.Sprintf(format, args...))
	}
}

func (s *TCPSlave) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		s.logf("客户端接入 %s", conn.RemoteAddr())
		s.wg.Add(1)
		go s.serve(conn)
	}
}

func (s *TCPSlave) serve(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		s.logf("客户端断开 %s", conn.RemoteAddr())
	}()
	hdr := make([]byte, 6)
	for {
		if _, err := io.ReadFull(conn, hdr); err != nil {
			return
		}
		txid := binary.BigEndian.Uint16(hdr[0:2])
		proto := binary.BigEndian.Uint16(hdr[2:4])
		length := int(binary.BigEndian.Uint16(hdr[4:6]))
		if proto != 0 || length < 2 || length > 254 {
			s.logf("非法 MBAP 头: proto=%d length=%d", proto, length)
			return
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(conn, body); err != nil {
			return
		}
		reqFrame := append(append([]byte{}, hdr...), body...)
		s.emit("RX", reqFrame)
		unit := body[0]
		pdu := body[1:]
		respPDU := s.bank.HandlePDU(unit, pdu)
		resp := make([]byte, 7+len(respPDU))
		binary.BigEndian.PutUint16(resp[0:2], txid)
		binary.BigEndian.PutUint16(resp[2:4], 0)
		binary.BigEndian.PutUint16(resp[4:6], uint16(len(respPDU)+1))
		resp[6] = unit
		copy(resp[7:], respPDU)
		s.emit("TX", resp)
		if _, err := conn.Write(resp); err != nil {
			return
		}
		s.logf("从站#%d ← %s  应答: %s", unit, DescribePDU(pdu), DescribePDU(respPDU))
	}
}

// Close stops listening and closes all clients.
func (s *TCPSlave) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	err := s.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
	return err
}

// RTUSlave is a Modbus RTU slave (simulator) on a serial port.
type RTUSlave struct {
	bank *Bank
	port serial.Port
	unit byte
	desc string

	mu     sync.Mutex
	closed bool
	done   chan struct{}
	wg     sync.WaitGroup
	wmu    sync.Mutex

	OnFrame   func(dir string, frame []byte)
	OnRequest func(line string)
}

// StartRTUSlave opens the serial port and answers requests addressed to
// cfg.Unit (0 answers every address). The port is read with a short
// timeout; a gap of a few milliseconds ends a frame, as Modbus RTU's
// inter-frame silence does.
func StartRTUSlave(cfg RTUConfig, bank *Bank) (*RTUSlave, error) {
	if bank == nil {
		bank = NewBank(100)
	}
	if cfg.Baud <= 0 {
		return nil, fmt.Errorf("波特率无效: %d", cfg.Baud)
	}
	if cfg.DataBits == 0 {
		cfg.DataBits = 8
	}
	if cfg.StopBits == 0 {
		cfg.StopBits = 1
	}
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
	_ = port.SetReadTimeout(5 * time.Millisecond)
	_ = port.ResetInputBuffer()
	s := &RTUSlave{bank: bank, port: port, unit: cfg.Unit, desc: fmt.Sprintf("%s @%d", cfg.Port, cfg.Baud), done: make(chan struct{})}
	s.wg.Add(1)
	go s.loop()
	return s, nil
}

func (s *RTUSlave) Desc() string { return s.desc }

func (s *RTUSlave) emit(dir string, frame []byte) {
	if s.OnFrame != nil {
		cp := make([]byte, len(frame))
		copy(cp, frame)
		s.OnFrame(dir, cp)
	}
}

func (s *RTUSlave) logf(format string, args ...any) {
	if s.OnRequest != nil {
		s.OnRequest(fmt.Sprintf(format, args...))
	}
}

func (s *RTUSlave) loop() {
	defer s.wg.Done()
	buf := make([]byte, 0, 300)
	tmp := make([]byte, 300)
	for {
		select {
		case <-s.done:
			return
		default:
		}
		n, err := s.port.Read(tmp)
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			continue
		}
		if n == 0 {
			if len(buf) == 0 {
				continue
			}
			s.handleFrame(buf)
			buf = buf[:0]
			continue
		}
		if len(buf)+n > cap(buf) {
			buf = buf[:0]
		}
		buf = append(buf, tmp[:n]...)
	}
}

func (s *RTUSlave) handleFrame(frame []byte) {
	s.emit("RX", frame)
	if len(frame) < 4 || !CheckCRC(frame) {
		s.logf("丢弃无效帧 (%d 字节, CRC 错误或过短)", len(frame))
		return
	}
	unit := frame[0]
	if s.unit != 0 && unit != s.unit {
		return // not for us
	}
	pdu := frame[1 : len(frame)-2]
	respPDU := s.bank.HandlePDU(unit, pdu)
	out := AppendCRC(append([]byte{unit}, respPDU...))
	s.emit("TX", out)
	s.wmu.Lock()
	_, err := s.port.Write(out)
	s.wmu.Unlock()
	if err != nil {
		s.logf("串口写入失败: %v", err)
		return
	}
	s.logf("从站#%d ← %s  应答: %s", unit, DescribePDU(pdu), DescribePDU(respPDU))
}

// Close closes the serial port and stops the loop.
func (s *RTUSlave) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.done)
	s.mu.Unlock()
	err := s.port.Close()
	s.wg.Wait()
	if err != nil && errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
