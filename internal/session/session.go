// Package session runs one link: it connects, reads and writes, keeps the
// last log entries in memory, records them to disk when asked, sends on a
// timer, and reconnects after a drop until the user stops it.
package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"atomgit.com/sensenlin91/engtool/internal/codec"
	"atomgit.com/sensenlin91/engtool/internal/link"
)

// State is where a session is.
type State int

const (
	StateIdle State = iota
	StateConnecting
	StateOnline
	StateReconnecting
	StateClosed
	StateError
)

func (s State) String() string {
	switch s {
	case StateConnecting:
		return "连接中"
	case StateOnline:
		return "在线"
	case StateReconnecting:
		return "重连中"
	case StateClosed:
		return "已断开"
	case StateError:
		return "故障"
	default:
		return "空闲"
	}
}

// Entry is one line of the session log: data sent or received, or a note.
type Entry struct {
	Time    time.Time
	Dir     string // TX, RX, SYS, ERR
	Tag     string // 定时, 心跳, 客户端 #3 ...
	Data    []byte // for TX/RX
	Message string // for SYS/ERR
}

// DisplayMode selects how bytes are rendered in the log.
type DisplayMode int

const (
	DisplayASCII DisplayMode = iota
	DisplayHEX
	DisplayBoth
)

var (
	// ErrNotOnline is returned by Write when the link is down.
	ErrNotOnline = errors.New("链路未连接")
	// ErrQueueFull is returned when the writer can't keep up.
	ErrQueueFull = errors.New("发送队列已满")
)

// Options configures a Session.
type Options struct {
	Link              link.Link
	AutoReconnect     bool
	ReconnectMin      time.Duration // default 500ms
	ReconnectMax      time.Duration // default 5s
	Heartbeat         []byte        // sent when idle for HeartbeatInterval; nil disables
	HeartbeatInterval time.Duration // default 10s when Heartbeat set
	RingSize          int           // default 2000 entries
	OnChange          func()        // called after every new entry or state change; must not block
}

type outMsg struct {
	data []byte
	tag  string
}

// Session is one running link with its log, timer and recorder.
type Session struct {
	opt Options

	mu        sync.Mutex
	state     State
	lastErr   string
	entries   []Entry
	head      int
	count     int
	rev       int64
	rec       *Recorder
	timedOn   bool
	timedStop chan struct{}
	rxBytes   uint64
	txBytes   uint64
	reconnect int
	running   bool
	ctx       context.Context
	cancel    context.CancelFunc
	writeCh   chan outMsg
}

// New returns a session for opt.Link. Call Start to connect.
func New(opt Options) *Session {
	if opt.ReconnectMin <= 0 {
		opt.ReconnectMin = 500 * time.Millisecond
	}
	if opt.ReconnectMax < opt.ReconnectMin {
		opt.ReconnectMax = 5 * time.Second
	}
	if opt.RingSize <= 0 {
		opt.RingSize = 2000
	}
	if len(opt.Heartbeat) > 0 && opt.HeartbeatInterval <= 0 {
		opt.HeartbeatInterval = 10 * time.Second
	}
	return &Session{opt: opt, state: StateIdle, entries: make([]Entry, opt.RingSize)}
}

// Link returns the link this session drives.
func (s *Session) Link() link.Link { return s.opt.Link }

// Start connects and keeps the session running (reconnecting if enabled)
// until Stop is called or the link fails with AutoReconnect off.
func (s *Session) Start() error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errors.New("会话已在运行")
	}
	s.running = true
	s.state = StateConnecting
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx, s.cancel = ctx, cancel
	s.writeCh = make(chan outMsg, 128)
	s.mu.Unlock()
	s.note("SYS", "", "", "开始连接 "+s.opt.Link.RemoteAddr())
	go s.run(ctx)
	return nil
}

// Stop disconnects and ends the session. It does not reconnect after it.
func (s *Session) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	wasRunning := s.running
	timedOn := s.timedOn
	stop := s.timedStop
	s.timedOn = false
	s.timedStop = nil
	s.running = false
	s.state = StateClosed
	s.mu.Unlock()

	if timedOn && stop != nil {
		close(stop)
	}
	if cancel != nil {
		cancel()
	}
	_ = s.opt.Link.Close()
	if wasRunning {
		s.note("SYS", "", "", "已断开")
	}
	s.closeRecorder()
	s.notify()
}

// State returns the current state.
func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// LastError returns the most recent connection error text.
func (s *Session) LastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// Stats returns bytes received, bytes sent and how many times it reconnected.
func (s *Session) Stats() (rx, tx uint64, reconnects int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rxBytes, s.txBytes, s.reconnect
}

// Revision grows with every new log entry, letting a view cache rendered lines.
func (s *Session) Revision() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// Recording reports whether received data is being recorded to disk.
func (s *Session) Recording() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec != nil
}

// TimedActive reports whether timed sending is on.
func (s *Session) TimedActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timedOn
}

func (s *Session) setState(st State, errMsg string) {
	s.mu.Lock()
	s.state = st
	if errMsg != "" {
		s.lastErr = errMsg
	}
	s.mu.Unlock()
	s.notify()
}

func (s *Session) notify() {
	if s.opt.OnChange != nil {
		s.opt.OnChange()
	}
}

// note appends a SYS/ERR entry.
func (s *Session) note(dir, tag, _ string, text string) {
	s.appendEntry(Entry{Time: time.Now(), Dir: dir, Tag: tag, Message: text})
}

func (s *Session) appendEntry(e Entry) {
	s.mu.Lock()
	old := s.entries[s.head]
	s.entries[s.head] = e
	s.head = (s.head + 1) % len(s.entries)
	if s.count < len(s.entries) {
		s.count++
	}
	s.rev++
	rec := s.rec
	if e.Dir == "RX" {
		s.rxBytes += uint64(len(e.Data))
	} else if e.Dir == "TX" {
		s.txBytes += uint64(len(e.Data))
	} else {
		_ = old
	}
	s.mu.Unlock()

	if rec != nil {
		rec.WriteEntry(FormatFull(e))
		if e.Dir == "RX" && len(e.Data) > 0 {
			rec.WriteRX(e.Data)
		}
	}
	s.notify()
}

// Snapshot returns the log entries from oldest to newest.
func (s *Session) Snapshot() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, s.count)
	start := (s.head - s.count + len(s.entries)) % len(s.entries)
	for i := 0; i < s.count; i++ {
		out = append(out, s.entries[(start+i)%len(s.entries)])
	}
	return out
}

// Clear empties the in-memory log (the recorded files stay).
func (s *Session) Clear() {
	s.mu.Lock()
	s.head, s.count = 0, 0
	s.rev++
	s.mu.Unlock()
	s.notify()
}

// Write queues data to send. It fails unless the link is online.
func (s *Session) Write(data []byte, tag string) error {
	if len(data) == 0 {
		return errors.New("发送内容为空")
	}
	s.mu.Lock()
	st, ch := s.state, s.writeCh
	s.mu.Unlock()
	if st != StateOnline || ch == nil {
		return ErrNotOnline
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case ch <- outMsg{data: cp, tag: tag}:
		return nil
	default:
		return ErrQueueFull
	}
}

// StartTimed sends payload every interval until StopTimed or Stop.
func (s *Session) StartTimed(payload []byte, interval time.Duration) error {
	if len(payload) == 0 {
		return errors.New("定时发送内容为空")
	}
	if interval < 10*time.Millisecond {
		return fmt.Errorf("定时发送周期过短: %v", interval)
	}
	s.mu.Lock()
	if s.timedStop != nil {
		close(s.timedStop)
		s.timedStop = nil
		s.timedOn = false
	}
	stop := make(chan struct{})
	s.timedStop = stop
	s.timedOn = true
	data := make([]byte, len(payload))
	copy(data, payload)
	s.mu.Unlock()
	s.note("SYS", "定时", "", fmt.Sprintf("定时发送已启动: 每 %v 发送 %d 字节", interval, len(data)))

	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				// Skip ticks while offline; the next tick tries again.
				if err := s.Write(data, "定时"); err != nil && !errors.Is(err, ErrNotOnline) {
					s.note("ERR", "定时", "", "定时发送失败: "+err.Error())
				}
			}
		}
	}()
	return nil
}

// StopTimed stops timed sending, if on.
func (s *Session) StopTimed() {
	s.mu.Lock()
	stop := s.timedStop
	was := s.timedOn
	s.timedStop = nil
	s.timedOn = false
	s.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if was {
		s.note("SYS", "定时", "", "定时发送已停止")
	}
}

// StartRecord starts writing the session log (both directions, hex and
// ASCII) and the raw received stream to disk. basePath gets ".log" and
// ".rx" suffixes appended; the returned paths are the files opened.
func (s *Session) StartRecord(basePath string) (logPath, rxPath string, err error) {
	if basePath == "" {
		return "", "", errors.New("存盘路径为空")
	}
	if err := os.MkdirAll(filepath.Dir(basePath), 0o755); err != nil {
		return "", "", err
	}
	rec, err := OpenRecorder(basePath)
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	old := s.rec
	s.rec = rec
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	s.note("SYS", "", "", "开始存盘: "+rec.LogPath()+" , "+rec.RXPath())
	return rec.LogPath(), rec.RXPath(), nil
}

// StopRecord stops recording to disk.
func (s *Session) StopRecord() {
	s.mu.Lock()
	rec := s.rec
	s.rec = nil
	s.mu.Unlock()
	if rec != nil {
		rec.Close()
		s.note("SYS", "", "", "已停止存盘: "+rec.LogPath())
	}
}

func (s *Session) closeRecorder() {
	s.mu.Lock()
	rec := s.rec
	s.rec = nil
	s.mu.Unlock()
	if rec != nil {
		rec.Close()
	}
}

// run is the reconnect loop.
func (s *Session) run(ctx context.Context) {
	backoff := s.opt.ReconnectMin
	first := true
	for {
		if ctx.Err() != nil {
			return
		}
		s.setState(StateConnecting, "")
		err := s.opt.Link.Open(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.note("ERR", "", "", "连接失败: "+err.Error())
			if !s.opt.AutoReconnect {
				s.setState(StateError, err.Error())
				s.finishRun()
				return
			}
			s.setState(StateReconnecting, err.Error())
			if !sleepCtx(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, s.opt.ReconnectMax)
			continue
		}
		backoff = s.opt.ReconnectMin
		s.setState(StateOnline, "")
		if first {
			s.note("SYS", "", "", "已连接: "+remoteOf(s.opt.Link))
			first = false
		} else {
			s.mu.Lock()
			s.reconnect++
			s.mu.Unlock()
			s.note("SYS", "", "", "重连成功: "+remoteOf(s.opt.Link))
		}
		err = s.online(ctx)
		_ = s.opt.Link.Close()
		if ctx.Err() != nil {
			return
		}
		if !s.opt.AutoReconnect {
			s.note("ERR", "", "", "连接断开: "+errText(err))
			s.setState(StateError, errText(err))
			s.finishRun()
			return
		}
		s.note("SYS", "", "", fmt.Sprintf("连接断开，%v 后重连: %s", backoff, errText(err)))
		s.setState(StateReconnecting, errText(err))
		if !sleepCtx(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff, s.opt.ReconnectMax)
	}
}

// finishRun marks the session stopped after run returns on its own.
func (s *Session) finishRun() {
	s.mu.Lock()
	s.running = false
	timedOn, stop := s.timedOn, s.timedStop
	s.timedOn, s.timedStop = false, nil
	s.mu.Unlock()
	if timedOn && stop != nil {
		close(stop)
	}
}

type rxMsg struct {
	data []byte
	err  error
}

// online runs one connection until it fails or the session stops.
func (s *Session) online(ctx context.Context) error {
	// Frames queued for a previous connection must not leak into this one.
	for {
		select {
		case <-s.writeCh:
			continue
		default:
		}
		break
	}

	rx := make(chan rxMsg, 8)
	readCtx, cancelRead := context.WithCancel(ctx)
	defer cancelRead()
	rxDone := make(chan struct{})
	go func() {
		defer close(rxDone)
		buf := make([]byte, 8192)
		for {
			n, err := s.opt.Link.Read(buf)
			if n > 0 {
				d := make([]byte, n)
				copy(d, buf[:n])
				select {
				case rx <- rxMsg{data: d}:
				case <-readCtx.Done():
					return
				}
			}
			if err != nil {
				select {
				case rx <- rxMsg{err: err}:
				case <-readCtx.Done():
				}
				return
			}
			if readCtx.Err() != nil {
				return
			}
		}
	}()

	var hbTicker *time.Ticker
	var hbC <-chan time.Time
	if len(s.opt.Heartbeat) > 0 {
		hbTicker = time.NewTicker(s.opt.HeartbeatInterval)
		defer hbTicker.Stop()
		hbC = hbTicker.C
	}
	lastActivity := time.Now()
	for {
		select {
		case <-ctx.Done():
			cancelRead()
			_ = s.opt.Link.Close()
			<-rxDone
			return ctx.Err()
		case m := <-rx:
			if len(m.data) > 0 {
				lastActivity = time.Now()
				s.appendEntry(Entry{Time: time.Now(), Dir: "RX", Data: m.data})
			}
			if m.err != nil {
				cancelRead()
				return m.err
			}
		case out := <-s.writeCh:
			if _, err := s.opt.Link.Write(out.data); err != nil {
				cancelRead()
				_ = s.opt.Link.Close()
				return err
			}
			lastActivity = time.Now()
			s.appendEntry(Entry{Time: time.Now(), Dir: "TX", Tag: out.tag, Data: out.data})
		case <-hbC:
			if time.Since(lastActivity) >= s.opt.HeartbeatInterval {
				if _, err := s.opt.Link.Write(s.opt.Heartbeat); err != nil {
					cancelRead()
					_ = s.opt.Link.Close()
					return err
				}
				lastActivity = time.Now()
				s.appendEntry(Entry{Time: time.Now(), Dir: "TX", Tag: "心跳", Data: s.opt.Heartbeat})
			}
		}
	}
}

func remoteOf(l link.Link) string {
	if r := l.RemoteAddr(); r != "" {
		return r
	}
	return l.Name()
}

func errText(err error) string {
	if err == nil {
		return "未知原因"
	}
	return err.Error()
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func nextBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		next = max
	}
	if next <= 0 {
		next = time.Second
	}
	return next
}

// FormatEntry renders one entry for the on-screen log.
func FormatEntry(e Entry, display DisplayMode) string {
	if e.Dir == "SYS" || e.Dir == "ERR" || len(e.Data) == 0 && e.Message != "" {
		ts := e.Time.Format("15:04:05.000")
		if e.Tag != "" {
			return fmt.Sprintf("%s %s(%s) %s", ts, e.Dir, e.Tag, e.Message)
		}
		return fmt.Sprintf("%s %s %s", ts, e.Dir, e.Message)
	}
	return fmt.Sprintf("%s %s", e.Time.Format("15:04:05.000"), formatBody(e, display))
}

func formatBody(e Entry, display DisplayMode) string {
	head := e.Dir
	if e.Tag != "" {
		head += "(" + e.Tag + ")"
	}
	var body string
	switch display {
	case DisplayASCII:
		body = codec.EncodeASCII(e.Data)
	case DisplayHEX:
		body = codec.EncodeHex(e.Data)
	default:
		body = codec.EncodeHex(e.Data) + " | " + codec.EncodeASCII(e.Data)
	}
	return head + " " + body
}

// FormatFull renders an entry for the recorded log file: full date, both
// hex and ASCII, one line always.
func FormatFull(e Entry) string {
	ts := e.Time.Format("2006-01-02 15:04:05.000")
	if e.Dir == "SYS" || e.Dir == "ERR" || len(e.Data) == 0 {
		if e.Tag != "" {
			return fmt.Sprintf("%s %s(%s) %s\n", ts, e.Dir, e.Tag, e.Message)
		}
		return fmt.Sprintf("%s %s %s\n", ts, e.Dir, e.Message)
	}
	head := e.Dir
	if e.Tag != "" {
		head += "(" + e.Tag + ")"
	}
	return fmt.Sprintf("%s %s %s | %s\n", ts, head, codec.EncodeHex(e.Data), codec.EncodeASCII(e.Data))
}
