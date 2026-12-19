package modbus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

// RTUConfig describes the serial line and slave address for Modbus RTU.
type RTUConfig struct {
	Port     string
	Baud     int
	DataBits int
	Parity   string
	StopBits int
	Unit     byte
	Timeout  time.Duration
}

// Master is a Modbus master (client) for RTU over serial or TCP. Its
// methods are safe for concurrent use and serialize the exchanges.
type Master struct {
	mu      sync.Mutex
	kind    string
	unit    byte
	timeout time.Duration
	conn    net.Conn
	port    serial.Port
	txid    uint16
	desc    string

	// OnFrame, when set, sees every raw frame sent and received (the
	// complete RTU frame with CRC, or the complete MBAP frame).
	OnFrame func(dir string, frame []byte)
}

func (m *Master) Kind() string { return m.kind }
func (m *Master) Desc() string { return m.desc }
func (m *Master) Unit() byte   { return m.unit }

// SetUnit changes the slave address / unit identifier for later requests.
func (m *Master) SetUnit(u byte) {
	m.mu.Lock()
	m.unit = u
	m.mu.Unlock()
}

// OpenRTU opens the serial port for Modbus RTU.
func OpenRTU(cfg RTUConfig) (*Master, error) {
	if strings.TrimSpace(cfg.Port) == "" {
		return nil, errors.New("串口号不能为空，例如 COM3")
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
	if cfg.Timeout <= 0 {
		cfg.Timeout = time.Second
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
	_ = port.SetReadTimeout(50 * time.Millisecond)
	_ = port.ResetInputBuffer()
	return &Master{
		kind:    "rtu",
		unit:    cfg.Unit,
		timeout: cfg.Timeout,
		port:    port,
		desc:    fmt.Sprintf("%s @%d %d%s%d", cfg.Port, cfg.Baud, cfg.DataBits, parityLetter(cfg.Parity), cfg.StopBits),
	}, nil
}

func parityLetter(p string) string {
	switch p {
	case "even":
		return "E"
	case "odd":
		return "O"
	case "mark":
		return "M"
	case "space":
		return "S"
	default:
		return "N"
	}
}

// OpenTCP connects to a Modbus TCP server (gateway).
func OpenTCP(addr string, unit byte, timeout time.Duration) (*Master, error) {
	addr = strings.TrimSpace(addr)
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return nil, fmt.Errorf("目标地址必须为 host:port，当前为 %q", addr)
	}
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, fmt.Errorf("连接 %s 失败: %w", addr, err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	return &Master{kind: "tcp", unit: unit, timeout: timeout, conn: conn, desc: addr}, nil
}

// Close releases the connection or serial port.
func (m *Master) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var err error
	if m.conn != nil {
		err = m.conn.Close()
		m.conn = nil
	}
	if m.port != nil {
		err = m.port.Close()
		m.port = nil
	}
	return err
}

func (m *Master) emit(dir string, frame []byte) {
	if m.OnFrame != nil {
		cp := make([]byte, len(frame))
		copy(cp, frame)
		m.OnFrame(dir, cp)
	}
}

// Exchange sends one request PDU and returns the response PDU. A Modbus
// exception response becomes an *ExceptionError.
func (m *Master) Exchange(pdu []byte) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(pdu) == 0 {
		return nil, errors.New("空请求")
	}
	var resp []byte
	var err error
	switch m.kind {
	case "rtu":
		resp, err = m.exchangeRTU(pdu)
	case "tcp":
		resp, err = m.exchangeTCP(pdu)
	default:
		return nil, errors.New("未知的 Modbus 传输方式")
	}
	if err != nil {
		return nil, err
	}
	if len(resp) == 0 {
		return nil, errors.New("响应为空")
	}
	if resp[0]&0x80 != 0 {
		code := byte(0)
		if len(resp) > 1 {
			code = resp[1]
		}
		return nil, &ExceptionError{FC: resp[0] & 0x7F, Code: code}
	}
	if resp[0] != pdu[0] {
		return nil, fmt.Errorf("响应功能码 0x%02X 与请求 0x%02X 不匹配", resp[0], pdu[0])
	}
	return resp, nil
}

func (m *Master) exchangeRTU(pdu []byte) ([]byte, error) {
	if m.port == nil {
		return nil, errors.New("串口未打开")
	}
	req := AppendCRC(append([]byte{m.unit}, pdu...))
	m.emit("TX", req)
	_ = m.port.ResetInputBuffer()
	if _, err := m.port.Write(req); err != nil {
		return nil, fmt.Errorf("串口写入失败: %w", err)
	}
	frame, err := m.readRTUFrame()
	if err != nil {
		return nil, err
	}
	m.emit("RX", frame)
	if len(frame) < 5 {
		return nil, fmt.Errorf("响应帧过短 (%d 字节)", len(frame))
	}
	if frame[0] != m.unit {
		return nil, fmt.Errorf("响应从站地址 %d 与请求 %d 不一致", frame[0], m.unit)
	}
	if !CheckCRC(frame) {
		return nil, errors.New("响应 CRC 校验失败")
	}
	return frame[1 : len(frame)-2], nil
}

// readRTUFrame reads the response, deciding its length from the header.
func (m *Master) readRTUFrame() ([]byte, error) {
	deadline := time.Now().Add(m.timeout)
	buf := make([]byte, 0, 256)
	one := make([]byte, 1)
	need := 0
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if len(buf) > 0 {
				break
			}
			return nil, errors.New("等待响应超时")
		}
		rt := remaining
		if rt > 50*time.Millisecond {
			rt = 50 * time.Millisecond
		}
		_ = m.port.SetReadTimeout(rt)
		n, err := m.port.Read(one)
		if err != nil {
			return nil, fmt.Errorf("串口读取失败: %w", err)
		}
		if n == 0 {
			// A gap after some bytes ends the frame in Modbus RTU.
			if len(buf) > 0 {
				break
			}
			continue
		}
		buf = append(buf, one[0])
		if len(buf) == 2 {
			fc := buf[1]
			switch {
			case fc&0x80 != 0:
				need = 5
			case fc >= 1 && fc <= 4:
				need = 0 // decided after the byte count arrives
			default:
				need = 8
			}
		}
		if len(buf) == 3 && need == 0 {
			need = 3 + int(buf[2]) + 2
		}
		if need > 0 && len(buf) >= need {
			break
		}
	}
	return buf, nil
}

func (m *Master) exchangeTCP(pdu []byte) ([]byte, error) {
	if m.conn == nil {
		return nil, errors.New("TCP 未连接")
	}
	m.txid++
	txid := m.txid
	req := make([]byte, 7+len(pdu))
	binary.BigEndian.PutUint16(req[0:2], txid)
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint16(req[4:6], uint16(len(pdu)+1))
	req[6] = m.unit
	copy(req[7:], pdu)
	m.emit("TX", req)
	_ = m.conn.SetDeadline(time.Now().Add(m.timeout))
	defer func() { _ = m.conn.SetDeadline(time.Time{}) }()
	if _, err := m.conn.Write(req); err != nil {
		return nil, fmt.Errorf("TCP 写入失败: %w", err)
	}
	hdr := make([]byte, 6)
	if _, err := io.ReadFull(m.conn, hdr); err != nil {
		return nil, fmt.Errorf("等待响应超时或连接断开: %w", err)
	}
	rtxid := binary.BigEndian.Uint16(hdr[0:2])
	proto := binary.BigEndian.Uint16(hdr[2:4])
	length := int(binary.BigEndian.Uint16(hdr[4:6]))
	if proto != 0 {
		return nil, fmt.Errorf("MBAP 协议标识异常: %d", proto)
	}
	if length < 2 || length > 254 {
		return nil, fmt.Errorf("MBAP 长度异常: %d", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(m.conn, body); err != nil {
		return nil, fmt.Errorf("读取响应体失败: %w", err)
	}
	frame := append(hdr, body...)
	m.emit("RX", frame)
	if rtxid != txid {
		return nil, fmt.Errorf("事务号不匹配: 请求 %d 响应 %d", txid, rtxid)
	}
	return body[1:], nil // skip unit id
}

func readBitsRequest(fc byte, addr, qty uint16) []byte {
	return []byte{fc, byte(addr >> 8), byte(addr), byte(qty >> 8), byte(qty)}
}

// ReadCoils reads qty coils from addr (FC 01).
func (m *Master) ReadCoils(addr, qty uint16) ([]bool, error) {
	resp, err := m.Exchange(readBitsRequest(FCReadCoils, addr, qty))
	if err != nil {
		return nil, err
	}
	if len(resp) < 2 || int(resp[1]) != len(resp)-2 {
		return nil, errors.New("线圈响应长度不符")
	}
	return UnpackBits(resp[2:], int(qty)), nil
}

// ReadDiscreteInputs reads qty discrete inputs from addr (FC 02).
func (m *Master) ReadDiscreteInputs(addr, qty uint16) ([]bool, error) {
	resp, err := m.Exchange(readBitsRequest(FCReadDiscreteInputs, addr, qty))
	if err != nil {
		return nil, err
	}
	if len(resp) < 2 || int(resp[1]) != len(resp)-2 {
		return nil, errors.New("离散量响应长度不符")
	}
	return UnpackBits(resp[2:], int(qty)), nil
}

func parseRegs(resp []byte, qty uint16) ([]uint16, error) {
	if len(resp) < 2 || int(resp[1]) != int(qty)*2 || len(resp) != 2+int(qty)*2 {
		return nil, errors.New("寄存器响应长度不符")
	}
	out := make([]uint16, qty)
	for i := 0; i < int(qty); i++ {
		out[i] = binary.BigEndian.Uint16(resp[2+i*2:])
	}
	return out, nil
}

// ReadHoldingRegisters reads qty holding registers from addr (FC 03).
func (m *Master) ReadHoldingRegisters(addr, qty uint16) ([]uint16, error) {
	resp, err := m.Exchange(readBitsRequest(FCReadHoldingRegisters, addr, qty))
	if err != nil {
		return nil, err
	}
	return parseRegs(resp, qty)
}

// ReadInputRegisters reads qty input registers from addr (FC 04).
func (m *Master) ReadInputRegisters(addr, qty uint16) ([]uint16, error) {
	resp, err := m.Exchange(readBitsRequest(FCReadInputRegisters, addr, qty))
	if err != nil {
		return nil, err
	}
	return parseRegs(resp, qty)
}

// WriteSingleCoil sets one coil (FC 05).
func (m *Master) WriteSingleCoil(addr uint16, on bool) error {
	val := uint16(0x0000)
	if on {
		val = 0xFF00
	}
	resp, err := m.Exchange([]byte{FCWriteSingleCoil, byte(addr >> 8), byte(addr), byte(val >> 8), byte(val)})
	if err != nil {
		return err
	}
	if len(resp) != 5 {
		return errors.New("写线圈响应长度不符")
	}
	return nil
}

// WriteMultipleCoils writes bits starting at addr (FC 15). Quantities
// outside 1~1960 or a range past address 65535 are rejected before the
// request is sent.
func (m *Master) WriteMultipleCoils(addr uint16, bits []bool) error {
	if len(bits) < 1 || len(bits) > 1960 {
		return fmt.Errorf("写多个线圈数量须为 1~1960，当前 %d", len(bits))
	}
	if int(addr)+len(bits) > 65536 {
		return fmt.Errorf("写多个线圈地址越界：起始 %d 数量 %d 超过 65535", addr, len(bits))
	}
	packed := PackBits(bits)
	pdu := make([]byte, 6+len(packed))
	pdu[0] = FCWriteMultipleCoils
	binary.BigEndian.PutUint16(pdu[1:3], addr)
	binary.BigEndian.PutUint16(pdu[3:5], uint16(len(bits)))
	pdu[5] = byte(len(packed))
	copy(pdu[6:], packed)
	resp, err := m.Exchange(pdu)
	if err != nil {
		return err
	}
	if len(resp) != 5 {
		return errors.New("写多个线圈响应长度不符")
	}
	if gotAddr := binary.BigEndian.Uint16(resp[1:3]); gotAddr != addr {
		return fmt.Errorf("写多个线圈响应起始地址 %d 与请求 %d 不一致", gotAddr, addr)
	}
	if gotQty := binary.BigEndian.Uint16(resp[3:5]); int(gotQty) != len(bits) {
		return fmt.Errorf("写多个线圈响应数量 %d 与请求 %d 不一致", gotQty, len(bits))
	}
	return nil
}

// WriteSingleRegister writes one holding register (FC 06).
func (m *Master) WriteSingleRegister(addr, value uint16) error {
	resp, err := m.Exchange([]byte{FCWriteSingleRegister, byte(addr >> 8), byte(addr), byte(value >> 8), byte(value)})
	if err != nil {
		return err
	}
	if len(resp) != 5 {
		return errors.New("写寄存器响应长度不符")
	}
	return nil
}

// WriteMultipleRegisters writes values starting at addr (FC 16).
func (m *Master) WriteMultipleRegisters(addr uint16, values []uint16) error {
	if len(values) < 1 || len(values) > 123 {
		return fmt.Errorf("写多个寄存器数量须为 1~123，当前 %d", len(values))
	}
	pdu := make([]byte, 6+len(values)*2)
	pdu[0] = FCWriteMultipleRegisters
	binary.BigEndian.PutUint16(pdu[1:3], addr)
	binary.BigEndian.PutUint16(pdu[3:5], uint16(len(values)))
	pdu[5] = byte(len(values) * 2)
	for i, v := range values {
		binary.BigEndian.PutUint16(pdu[6+i*2:], v)
	}
	resp, err := m.Exchange(pdu)
	if err != nil {
		return err
	}
	if len(resp) != 5 {
		return errors.New("写多个寄存器响应长度不符")
	}
	if gotAddr := binary.BigEndian.Uint16(resp[1:3]); gotAddr != addr {
		return fmt.Errorf("写多个寄存器响应起始地址 %d 与请求 %d 不一致", gotAddr, addr)
	}
	if gotQty := binary.BigEndian.Uint16(resp[3:5]); int(gotQty) != len(values) {
		return fmt.Errorf("写多个寄存器响应数量 %d 与请求 %d 不一致", gotQty, len(values))
	}
	return nil
}
