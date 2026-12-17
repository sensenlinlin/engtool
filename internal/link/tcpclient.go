package link

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// TCPClient is an outgoing TCP connection. It can be opened again after
// Close, which is how the session reconnects.
type TCPClient struct {
	addr    string
	timeout time.Duration
	mu      sync.Mutex
	conn    net.Conn
	state   State
}

// NewTCPClient returns a closed link to addr ("host:port").
func NewTCPClient(addr string, timeout time.Duration) *TCPClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &TCPClient{addr: addr, timeout: timeout, state: StateClosed}
}

func (t *TCPClient) Name() string { return "TCP " + t.addr }

func (t *TCPClient) Open(ctx context.Context) error {
	host, port, err := net.SplitHostPort(t.addr)
	if err != nil || host == "" || port == "" {
		t.setState(StateError)
		return fmt.Errorf("目标地址必须为 host:port，当前为 %q", t.addr)
	}
	t.setState(StateConnecting)
	d := net.Dialer{Timeout: t.timeout, KeepAlive: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", t.addr)
	if err != nil {
		t.setState(StateError)
		return fmt.Errorf("连接 %s 失败: %w", t.addr, err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	t.mu.Lock()
	old := t.conn
	t.conn = conn
	t.state = StateOnline
	t.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (t *TCPClient) setState(s State) {
	t.mu.Lock()
	t.state = s
	t.mu.Unlock()
}

func (t *TCPClient) Read(p []byte) (int, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil {
		return 0, ErrNotConnected
	}
	return conn.Read(p)
}

func (t *TCPClient) Write(p []byte) (int, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil {
		return 0, ErrNotConnected
	}
	return conn.Write(p)
}

func (t *TCPClient) Close() error {
	t.mu.Lock()
	conn := t.conn
	t.conn = nil
	t.state = StateClosed
	t.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

func (t *TCPClient) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state
}

func (t *TCPClient) LocalAddr() string {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil {
		return ""
	}
	return conn.LocalAddr().String()
}

func (t *TCPClient) RemoteAddr() string { return t.addr }
