package iec104

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"atomgit.com/sensenlin91/engtool/internal/codec"
)

// SlaveOptions configures the IEC104 slave simulator.
type SlaveOptions struct {
	Addr       string // listen address, e.g. "0.0.0.0:2404"; empty means that
	CommonAddr uint16 // common address of the station (ASDU CA)
	Points     []Point
	// OnLog receives frames and notes: dir is "TX", "RX" or "SYS".
	OnLog func(dir, text string)
}

// Slave is an IEC104 controlled station (server): it accepts one or more
// masters, answers STARTDT/TESTFR, serves general interrogations from its
// point table, executes single commands on matching single-point points,
// and can push spontaneous updates.
type Slave struct {
	ln         net.Listener
	commonAddr uint16
	OnLog      func(dir, text string)

	mu     sync.RWMutex
	points []Point
	conns  map[*slaveConn]struct{}
	closed bool
	acceptWg sync.WaitGroup
	connWg   sync.WaitGroup

	// Sent counts I-frames the slave has sent (statistics for the UI).
	Sent atomic.Int64
}

type slaveConn struct {
	s       *Slave
	c       net.Conn
	reader  *bufio.Reader
	wmu     sync.Mutex
	sendSeq uint16
	recvSeq uint16
	started atomic.Bool
}

// Listen starts the slave on opt.Addr (":2404" by default).
func Listen(opt SlaveOptions) (*Slave, error) {
	addr := opt.Addr
	if addr == "" {
		addr = "0.0.0.0:2404"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	s := &Slave{
		ln:         ln,
		commonAddr: opt.CommonAddr,
		OnLog:      opt.OnLog,
		points:     append([]Point(nil), opt.Points...),
		conns:      make(map[*slaveConn]struct{}),
	}
	s.acceptWg.Add(1)
	go s.acceptLoop()
	s.log("SYS", "从站已启动，监听 "+ln.Addr().String()+fmt.Sprintf("，公共地址 CA=%d", s.commonAddr))
	return s, nil
}

// Addr returns the bound listen address.
func (s *Slave) Addr() string { return s.ln.Addr().String() }

func (s *Slave) log(dir, text string) {
	if s.OnLog != nil {
		s.OnLog(dir, text)
	}
}

func (s *Slave) logFrame(dir string, frame []byte, note string) {
	if s.OnLog != nil {
		s.OnLog(dir, fmt.Sprintf("%s  %s", codec.EncodeHex(frame), note))
	}
}

// SetPoints replaces the simulated point table.
func (s *Slave) SetPoints(points []Point) {
	s.mu.Lock()
	s.points = append([]Point(nil), points...)
	s.mu.Unlock()
}

// Points returns a copy of the current table.
func (s *Slave) Points() []Point {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Point(nil), s.points...)
}

// Connected returns how many masters are connected.
func (s *Slave) Connected() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.conns)
}

func (s *Slave) acceptLoop() {
	defer s.acceptWg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		sc := &slaveConn{s: s, c: c, reader: bufio.NewReader(c)}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = c.Close()
			return
		}
		s.conns[sc] = struct{}{}
		s.mu.Unlock()
		s.log("SYS", "主站接入 "+c.RemoteAddr().String())
		s.connWg.Add(1)
		go sc.readLoop()
	}
}

// Close stops listening and closes every master connection.
func (s *Slave) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conns := make([]*slaveConn, 0, len(s.conns))
	for sc := range s.conns {
		conns = append(conns, sc)
	}
	s.mu.Unlock()
	err := s.ln.Close()
	for _, sc := range conns {
		_ = sc.c.Close()
	}
	s.acceptWg.Wait()
	s.connWg.Wait()
	return err
}

// Broadcast pushes the current point table as spontaneous (COT=3)
// updates to every started master. It returns the number of I-frames sent.
func (s *Slave) Broadcast() int {
	s.mu.RLock()
	pts := append([]Point(nil), s.points...)
	conns := make([]*slaveConn, 0, len(s.conns))
	for sc := range s.conns {
		conns = append(conns, sc)
	}
	s.mu.RUnlock()
	sent := 0
	for _, sc := range conns {
		if !sc.started.Load() {
			continue
		}
		for _, p := range pts {
			if err := sc.sendI(encodePoint(p, s.commonAddr, CotSpont), "I 突发上送 "+DescribePoint(p)); err == nil {
				sent++
			}
		}
	}
	return sent
}

func (sc *slaveConn) sendU(fn byte) {
	frame := encodeUFrame(fn)
	sc.wmu.Lock()
	_, err := sc.c.Write(frame)
	sc.wmu.Unlock()
	if err == nil {
		sc.s.logFrame("TX", frame, "U "+describeAPDU(apdu{kind: kindU, ufn: fn}))
	}
}

func (sc *slaveConn) sendS() {
	sc.wmu.Lock()
	frame := encodeSFrame(sc.recvSeq)
	_, err := sc.c.Write(frame)
	sc.wmu.Unlock()
	if err == nil {
		sc.s.logFrame("TX", frame, "S 确认")
	}
}

func (sc *slaveConn) sendI(asdu []byte, note string) error {
	sc.wmu.Lock()
	frame := encodeIFrame(sc.sendSeq, sc.recvSeq, asdu)
	sc.sendSeq = (sc.sendSeq + 1) & 0x7FFF
	_, err := sc.c.Write(frame)
	sc.wmu.Unlock()
	if err != nil {
		return err
	}
	sc.s.Sent.Add(1)
	sc.s.logFrame("TX", frame, note)
	return nil
}

func (sc *slaveConn) readLoop() {
	defer func() {
		_ = sc.c.Close()
		sc.s.mu.Lock()
		delete(sc.s.conns, sc)
		sc.s.mu.Unlock()
		sc.s.log("SYS", "主站断开 "+sc.c.RemoteAddr().String())
		sc.s.connWg.Done()
	}()
	hdr := make([]byte, 2)
	for {
		if _, err := io.ReadFull(sc.reader, hdr); err != nil {
			return
		}
		if hdr[0] != StartByte {
			sc.s.log("SYS", fmt.Sprintf("收到非 104 字节 0x%02X，关闭连接", hdr[0]))
			return
		}
		length := int(hdr[1])
		if length < 4 || length > 253 {
			sc.s.log("SYS", fmt.Sprintf("APDU 长度非法: %d", length))
			return
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(sc.reader, body); err != nil {
			return
		}
		frame := append(append([]byte{}, hdr...), body...)
		a, err := parseAPDU(frame)
		if err != nil {
			sc.s.log("SYS", "丢弃无法解析的报文: "+err.Error())
			continue
		}
		sc.s.logFrame("RX", frame, describeAPDU(a))
		switch a.kind {
		case kindU:
			switch a.ufn {
			case UStartDTAct:
				sc.started.Store(true)
				sc.sendU(UStartDTCon)
			case UStopDTAct:
				sc.started.Store(false)
				sc.sendU(UStopDTCon)
			case UTestFRAct:
				sc.sendU(UTestFRCon)
			}
		case kindS:
			// Acknowledgement of our I-frames; nothing to do.
		case kindI:
			sc.wmu.Lock()
			sc.recvSeq = (sc.recvSeq + 1) & 0x7FFF
			sc.wmu.Unlock()
			if len(a.asdu) == 0 {
				continue
			}
			sc.handleASDU(a.asdu)
		}
	}
}

func (sc *slaveConn) handleASDU(b []byte) {
	as, err := parseASDU(b)
	if err != nil {
		// Some request types (e.g. read commands) are outside the subset.
		sc.s.log("SYS", "收到请求: "+err.Error()+"（忽略）")
		return
	}
	ca := as.CommonAddr
	if ca == 0 {
		ca = sc.s.commonAddr
	}
	sc.s.log("SYS", "收到 "+describeASDU(as))
	if as.Cause != CotAct {
		return
	}
	switch as.TypeID {
	case TypeInterrogate:
		sc.s.log("SYS", fmt.Sprintf("响应总召唤 CA=%d", ca))
		_ = sc.sendI(encodeGI(ca, CotActCon), "I 总召激活确认")
		pts := sc.s.Points()
		for _, p := range pts {
			if p.At.IsZero() {
				p.At = time.Now()
			}
			if err := sc.sendI(encodePoint(p, ca, CotInrogen), "I 响应总召 "+DescribePoint(p)); err != nil {
				return
			}
		}
		_ = sc.sendI(encodeGI(ca, CotActTerm), "I 总召激活终止")

	case TypeSingleCmd:
		if len(b) < 10 {
			sc.s.log("SYS", "单点遥控报文过短，忽略")
			return
		}
		ioa := getIOA(b[6:9])
		sco := b[9]
		isSelect := sco&0x80 != 0
		on := sco&0x01 != 0
		// Confirm with COT=7, echoing the IOA and SCO.
		_ = sc.sendI(encodeSingleCommand(ioa, ca, CotActCon, on, isSelect), fmt.Sprintf("I 遥控确认 IOA=%d 值=%v", ioa, on))
		if isSelect {
			return // select only; the execute command follows
		}
		sc.s.mu.Lock()
		for i := range sc.s.points {
			if sc.s.points[i].TypeID == TypeSinglePoint && sc.s.points[i].IOA == ioa {
				sc.s.points[i].Value = boolVal(on)
				sc.s.points[i].At = time.Now()
			}
		}
		sc.s.mu.Unlock()
		sc.s.log("SYS", fmt.Sprintf("遥控执行: IOA=%d 置为 %v", ioa, on))

	default:
		// Unsupported request type: report it to the master as unknown type.
		if as.TypeID >= 45 && as.TypeID <= 51 {
			_ = sc.sendI(encodeASDU1(as.TypeID, CotUnknownType, ca, 0, nil), "I 未知类型(44)")
		}
	}
}

func boolVal(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// DefaultPoints returns a small simulation table: four single points
// (IOA 1..4, alternating states) and four short-float measurements
// (IOA 1001..1004).
func DefaultPoints() []Point {
	return []Point{
		{TypeID: TypeSinglePoint, IOA: 1, Value: 1},
		{TypeID: TypeSinglePoint, IOA: 2, Value: 0},
		{TypeID: TypeSinglePoint, IOA: 3, Value: 1},
		{TypeID: TypeSinglePoint, IOA: 4, Value: 0},
		{TypeID: TypeShortFloat, IOA: 1001, Value: 220.5},
		{TypeID: TypeShortFloat, IOA: 1002, Value: 5.125},
		{TypeID: TypeShortFloat, IOA: 1003, Value: 0.75},
		{TypeID: TypeShortFloat, IOA: 1004, Value: 50.0},
	}
}
