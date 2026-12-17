package iec104

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"atomgit.com/sensenlin91/engtool/internal/codec"
)

// Master is an IEC104 controlling station (client). It connects, starts
// data transfer (STARTDT), can send general interrogations and test
// frames, acknowledges received I-frames with S-frames, and collects the
// points the slave reports.
type Master struct {
	addr   string
	conn   net.Conn
	reader *bufio.Reader

	wmu     sync.Mutex
	sendSeq uint16
	recvSeq uint16

	started   atomic.Bool
	startedCh chan struct{}
	done      chan struct{}
	closeOnce sync.Once

	mu     sync.Mutex
	points map[pointKey]Point
	order  []pointKey

	// OnPoint is called (from the reader goroutine) for each information
	// object received.
	OnPoint func(Point)
	// OnLog receives every frame and state note: dir is "TX", "RX" or "SYS".
	OnLog func(dir, text string)
	// OnState is called when the connection ends.
	OnState func(online bool, reason string)
}

type pointKey struct {
	typ byte
	ioa uint32
}

// Dial connects to an IEC104 slave at addr ("host:2404").
func Dial(addr string, timeout time.Duration) (*Master, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, fmt.Errorf("连接 %s 失败: %w", addr, err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	m := &Master{
		addr:      addr,
		conn:      conn,
		reader:    bufio.NewReader(conn),
		startedCh: make(chan struct{}, 1),
		done:      make(chan struct{}),
		points:    make(map[pointKey]Point),
	}
	go m.readLoop()
	return m, nil
}

func (m *Master) Addr() string { return m.addr }

func (m *Master) log(dir, text string) {
	if m.OnLog != nil {
		m.OnLog(dir, text)
	}
}

func (m *Master) logFrame(dir string, frame []byte, note string) {
	if m.OnLog != nil {
		m.OnLog(dir, fmt.Sprintf("%s  %s", codec.EncodeHex(frame), note))
	}
}

// writeRaw sends bytes and logs the frame.
func (m *Master) writeRaw(frame []byte, note string) error {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	if _, err := m.conn.Write(frame); err != nil {
		return err
	}
	m.logFrame("TX", frame, note)
	return nil
}

func (m *Master) sendU(fn byte) error {
	note := "U " + describeAPDU(apdu{kind: kindU, ufn: fn})
	return m.writeRaw(encodeUFrame(fn), note)
}

// sendI must be called with wmu held.
func (m *Master) sendILocked(asdu []byte, note string) error {
	frame := encodeIFrame(m.sendSeq, m.recvSeq, asdu)
	m.sendSeq = (m.sendSeq + 1) & 0x7FFF
	if _, err := m.conn.Write(frame); err != nil {
		return err
	}
	m.logFrame("TX", frame, note)
	return nil
}

func (m *Master) sendI(asdu []byte, note string) error {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	return m.sendILocked(asdu, note)
}

func (m *Master) sendS() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	frame := encodeSFrame(m.recvSeq)
	if _, err := m.conn.Write(frame); err != nil {
		return
	}
	m.logFrame("TX", frame, "S 确认")
}

// Start sends STARTDT act and waits for the slave's confirm.
func (m *Master) Start() error {
	if m.started.Load() {
		return nil
	}
	if err := m.sendU(UStartDTAct); err != nil {
		return err
	}
	select {
	case <-m.startedCh:
		return nil
	case <-m.done:
		return errors.New("连接已断开")
	case <-time.After(5 * time.Second):
		return errors.New("等待 STARTDT 确认超时，对端可能不是 IEC104 从站或未就绪")
	}
}

// Interrogation sends a general interrogation (C_IC_NA_1 act).
func (m *Master) Interrogation(commonAddr uint16) error {
	if !m.started.Load() {
		return errors.New("尚未完成 STARTDT，请先连接并启动数据传输")
	}
	return m.sendI(encodeGI(commonAddr, CotAct), fmt.Sprintf("I 总召唤 CA=%d", commonAddr))
}

// SendTestFrame sends TESTFR act.
func (m *Master) SendTestFrame() error {
	return m.sendU(UTestFRAct)
}

// Points returns the collected points ordered by type then address.
func (m *Master) Points() []Point {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Point, 0, len(m.order))
	for _, k := range m.order {
		out = append(out, m.points[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].TypeID != out[j].TypeID {
			return out[i].TypeID < out[j].TypeID
		}
		return out[i].IOA < out[j].IOA
	})
	return out
}

// Close closes the connection.
func (m *Master) Close() error {
	var err error
	m.closeOnce.Do(func() {
		close(m.done)
		err = m.conn.Close()
	})
	return err
}

func (m *Master) readLoop() {
	defer func() {
		_ = m.Close()
		if m.OnState != nil {
			m.OnState(false, "连接已断开")
		}
	}()
	hdr := make([]byte, 2)
	for {
		if _, err := io.ReadFull(m.reader, hdr); err != nil {
			m.log("SYS", "读取失败: "+err.Error())
			return
		}
		if hdr[0] != StartByte {
			m.log("SYS", fmt.Sprintf("收到非 104 字节 0x%02X，关闭连接", hdr[0]))
			return
		}
		length := int(hdr[1])
		if length < 4 || length > 253 {
			m.log("SYS", fmt.Sprintf("APDU 长度非法: %d，关闭连接", length))
			return
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(m.reader, body); err != nil {
			m.log("SYS", "读取 APDU 失败: "+err.Error())
			return
		}
		frame := append(append([]byte{}, hdr...), body...)
		a, err := parseAPDU(frame)
		if err != nil {
			m.log("SYS", "丢弃无法解析的报文: "+err.Error())
			continue
		}
		m.logFrame("RX", frame, describeAPDU(a))
		switch a.kind {
		case kindU:
			switch a.ufn {
			case UStartDTCon:
				m.started.Store(true)
				select {
				case m.startedCh <- struct{}{}:
				default:
				}
				m.log("SYS", "STARTDT 确认，数据传输已启动")
			case UStopDTCon:
				m.started.Store(false)
				m.log("SYS", "STOPDT 确认")
			case UTestFRAct:
				_ = m.sendU(UTestFRCon)
			case UTestFRCon:
				m.log("SYS", "TESTFR 确认")
			}
		case kindS:
			// The slave acknowledged our I-frames; nothing to do.
		case kindI:
			m.wmu.Lock()
			m.recvSeq = (m.recvSeq + 1) & 0x7FFF
			m.wmu.Unlock()
			if len(a.asdu) == 0 {
				m.sendS()
				continue
			}
			as, err := parseASDU(a.asdu)
			if err != nil {
				m.log("SYS", err.Error())
				m.sendS()
				continue
			}
			m.log("SYS", describeASDU(as))
			if !isMeasurementType(as.TypeID) {
				m.sendS()
				continue
			}
			for _, obj := range as.Objects {
				obj.At = time.Now()
				key := pointKey{typ: obj.TypeID, ioa: obj.IOA}
				m.mu.Lock()
				if _, ok := m.points[key]; !ok {
					m.order = append(m.order, key)
				}
				m.points[key] = obj
				m.mu.Unlock()
				if m.OnPoint != nil {
					m.OnPoint(obj)
				}
			}
			m.sendS()
		}
	}
}

// isMeasurementType reports whether objects of this type belong in the
// point table (as opposed to interrogation or command confirmations).
func isMeasurementType(t byte) bool {
	switch t {
	case TypeSinglePoint, TypeDoublePoint, TypeNormalized, TypeScaled, TypeShortFloat, 30, 31, 34, 35, 36:
		return true
	}
	return false
}

// SingleCommand sends C_SC_NA_1 (activate) to switch single point ioa.
func (m *Master) SingleCommand(ioa uint32, commonAddr uint16, on bool) error {
	if !m.started.Load() {
		return errors.New("尚未完成 STARTDT，请先连接并启动数据传输")
	}
	return m.sendI(encodeSingleCommand(ioa, commonAddr, CotAct, on, false), fmt.Sprintf("I 单点遥控 IOA=%d 置为 %v", ioa, on))
}

// DescribePoint renders a point in one line.
func DescribePoint(p Point) string {
	return fmt.Sprintf("%s IOA=%d 值=%s 品质=%s", p.KindText(), p.IOA, p.ValueText(), QualityText(p.Quality))
}
