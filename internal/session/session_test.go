package session

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"atomgit.com/sensenlin91/engtool/internal/link"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// echoServer accepts connections and echoes everything back.
type echoServer struct {
	ln   net.Listener
	wg   sync.WaitGroup
	recv atomic.Int64
	mode string // "echo" or "once" (echo one chunk then close)
}

func newEchoServer(t *testing.T, mode string) *echoServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &echoServer{ln: ln, mode: mode}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *echoServer) handle(c net.Conn) {
	defer c.Close()
	buf := make([]byte, 4096)
	for {
		n, err := c.Read(buf)
		if n > 0 {
			s.recv.Add(int64(n))
			_, _ = c.Write(buf[:n])
			if s.mode == "once" {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *echoServer) addr() string { return s.ln.Addr().String() }

func newTCP(addr string, reconnect bool) *Session {
	return New(Options{
		Link:          link.NewTCPClient(addr, time.Second),
		AutoReconnect: reconnect,
		ReconnectMin:  20 * time.Millisecond,
		ReconnectMax:  60 * time.Millisecond,
	})
}

func TestSendReceive(t *testing.T) {
	srv := newEchoServer(t, "echo")
	s := newTCP(srv.addr(), true)
	defer s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "online", func() bool { return s.State() == StateOnline })
	if err := s.Write([]byte("hello"), ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "echo", func() bool {
		for _, e := range s.Snapshot() {
			if e.Dir == "RX" && string(e.Data) == "hello" {
				return true
			}
		}
		return false
	})
	rx, tx, _ := s.Stats()
	if rx != 5 || tx != 5 {
		t.Errorf("stats rx=%d tx=%d, want 5/5", rx, tx)
	}
}

func TestAutoReconnect(t *testing.T) {
	srv := newEchoServer(t, "once")
	s := newTCP(srv.addr(), true)
	defer s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "online", func() bool { return s.State() == StateOnline })
	if err := s.Write([]byte("one"), ""); err != nil {
		t.Fatal(err)
	}
	// The server closes after echoing; the session must come back by itself.
	waitFor(t, "reconnect", func() bool {
		_, _, re := s.Stats()
		return re >= 1 && s.State() == StateOnline
	})
	if err := s.Write([]byte("two"), ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second echo", func() bool {
		for _, e := range s.Snapshot() {
			if e.Dir == "RX" && string(e.Data) == "two" {
				return true
			}
		}
		return false
	})
}

func TestNoReconnectGoesError(t *testing.T) {
	// A port nobody listens on: grab one and close it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	s := newTCP(addr, false)
	defer s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "error state", func() bool { return s.State() == StateError })
	if s.LastError() == "" {
		t.Error("LastError should describe the failure")
	}
}

func TestTimedSend(t *testing.T) {
	srv := newEchoServer(t, "echo")
	s := newTCP(srv.addr(), false)
	defer s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "online", func() bool { return s.State() == StateOnline })
	if err := s.StartTimed([]byte{0x01, 0x02}, 25*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "at least 3 timed frames", func() bool { return srv.recv.Load() >= 6 })
	s.StopTimed()
	// Allow an in-flight tick to land, then it must stay quiet.
	time.Sleep(80 * time.Millisecond)
	after := srv.recv.Load()
	time.Sleep(150 * time.Millisecond)
	if got := srv.recv.Load(); got != after {
		t.Errorf("timed send continued after StopTimed: %d -> %d", after, got)
	}
	foundTag := false
	for _, e := range s.Snapshot() {
		if e.Dir == "TX" && e.Tag == "定时" {
			foundTag = true
		}
	}
	if !foundTag {
		t.Error("timed TX entries should be tagged 定时")
	}
}

func TestRecordFiles(t *testing.T) {
	srv := newEchoServer(t, "echo")
	s := newTCP(srv.addr(), false)
	defer s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "online", func() bool { return s.State() == StateOnline })
	base := filepath.Join(t.TempDir(), "rec")
	logPath, rxPath, err := s.StartRecord(base)
	if err != nil {
		t.Fatal(err)
	}
	if logPath != base+".log" || rxPath != base+".rx" {
		t.Fatalf("unexpected paths %q %q", logPath, rxPath)
	}
	if err := s.Write([]byte{0x41, 0x42, 0x0D, 0x0A}, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "recorded rx", func() bool {
		b, _ := os.ReadFile(rxPath)
		return string(b) == "AB\r\n"
	})
	s.StopRecord()
	logBytes, _ := os.ReadFile(logPath)
	logText := string(logBytes)
	if !strings.Contains(logText, "TX 41 42 0D 0A | AB..") {
		t.Errorf("log missing formatted TX line:\n%s", logText)
	}
	if !strings.Contains(logText, "RX 41 42 0D 0A | AB..") {
		t.Errorf("log missing formatted RX line:\n%s", logText)
	}
	if !strings.Contains(logText, "开始存盘") {
		t.Errorf("log missing recording marker:\n%s", logText)
	}
}

func TestFormatEntry(t *testing.T) {
	e := Entry{Time: time.Date(2026, 12, 17, 19, 30, 0, 123000000, time.UTC), Dir: "RX", Tag: "定时", Data: []byte{0x41, 0x00}}
	got := FormatEntry(e, DisplayHEX)
	if got != "19:30:00.123 RX(定时) 41 00" {
		t.Errorf("hex format = %q", got)
	}
	got = FormatEntry(e, DisplayBoth)
	if got != "19:30:00.123 RX(定时) 41 00 | A." {
		t.Errorf("both format = %q", got)
	}
	sys := Entry{Time: e.Time, Dir: "SYS", Message: "已连接"}
	if got := FormatEntry(sys, DisplayASCII); got != "19:30:00.123 SYS 已连接" {
		t.Errorf("sys format = %q", got)
	}
	full := FormatFull(e)
	if !strings.HasPrefix(full, "2026-12-17 19:30:00.123 RX(定时) 41 00 | A.") {
		t.Errorf("full format = %q", full)
	}
}

func TestUDPLinkLoopback(t *testing.T) {
	ctx := context.Background()
	a := link.NewUDP("127.0.0.1:0", "")
	if err := a.Open(ctx); err != nil {
		t.Skipf("udp unavailable: %v", err)
	}
	defer a.Close()
	b := link.NewUDP("127.0.0.1:0", a.LocalAddr())
	if err := b.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// b writes to a's port; a learns b as its peer and answers it.
	if _, err := b.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	readOnce := func(l link.Link) (string, error) {
		type res struct {
			s   string
			err error
		}
		ch := make(chan res, 1)
		go func() {
			buf := make([]byte, 64)
			n, err := l.Read(buf)
			ch <- res{string(buf[:n]), err}
		}()
		select {
		case r := <-ch:
			return r.s, r.err
		case <-time.After(3 * time.Second):
			return "", context.DeadlineExceeded
		}
	}
	if got, err := readOnce(a); err != nil || got != "ping" {
		t.Fatalf("a read %q, %v", got, err)
	}
	if _, err := a.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	if got, err := readOnce(b); err != nil || got != "pong" {
		t.Fatalf("b read %q, %v", got, err)
	}
	if a.RemoteAddr() != b.LocalAddr() {
		t.Errorf("a peer = %q, want %q", a.RemoteAddr(), b.LocalAddr())
	}
}

var _ = bytes.Equal
var _ = io.EOF
