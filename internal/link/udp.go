package link

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
)

// UDP is a UDP socket as a Link. It binds a local address (default :0)
// and sends to the configured remote, or to the last peer it heard from
// when no remote is configured.
type UDP struct {
	localSpec  string
	remoteSpec string

	mu       sync.Mutex
	conn     *net.UDPConn
	remote   *net.UDPAddr
	lastPeer *net.UDPAddr
	state    State
}

// NewUDP creates a closed UDP link. local is like ":9000" or
// "0.0.0.0:9000" (empty means any free port); remote is optional
// ("192.168.1.20:5000") unless the user only replies to received datagrams.
func NewUDP(local, remote string) *UDP {
	if strings.TrimSpace(local) == "" {
		local = ":0"
	}
	return &UDP{localSpec: local, remoteSpec: strings.TrimSpace(remote), state: StateClosed}
}

func (u *UDP) Name() string { return "UDP " + u.localSpec }

func (u *UDP) Open(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	local, err := net.ResolveUDPAddr("udp", u.localSpec)
	if err != nil {
		return fmt.Errorf("本地地址无效 %q: %w", u.localSpec, err)
	}
	var remote *net.UDPAddr
	if u.remoteSpec != "" {
		remote, err = net.ResolveUDPAddr("udp", u.remoteSpec)
		if err != nil {
			return fmt.Errorf("远端地址无效 %q: %w", u.remoteSpec, err)
		}
	}
	conn, err := net.ListenUDP("udp", local)
	if err != nil {
		u.setState(StateError)
		return fmt.Errorf("绑定 UDP %s 失败: %w", u.localSpec, err)
	}
	_ = conn.SetReadBuffer(1 << 20)
	u.mu.Lock()
	u.conn = conn
	u.remote = remote
	u.lastPeer = nil
	u.state = StateOnline
	u.mu.Unlock()
	return nil
}

func (u *UDP) setState(s State) {
	u.mu.Lock()
	u.state = s
	u.mu.Unlock()
}

func (u *UDP) Read(p []byte) (int, error) {
	u.mu.Lock()
	conn := u.conn
	u.mu.Unlock()
	if conn == nil {
		return 0, ErrNotConnected
	}
	n, from, err := conn.ReadFromUDP(p)
	if n > 0 && from != nil {
		u.mu.Lock()
		u.lastPeer = from
		u.mu.Unlock()
	}
	return n, err
}

// Write sends to the configured remote, or to the last peer that sent a
// datagram when no remote was configured.
func (u *UDP) Write(p []byte) (int, error) {
	u.mu.Lock()
	conn := u.conn
	target := u.remote
	if target == nil {
		target = u.lastPeer
	}
	u.mu.Unlock()
	if conn == nil {
		return 0, ErrNotConnected
	}
	if target == nil {
		return 0, errors.New("未设置远端地址，且尚未收到任何数据报，无法确定目标")
	}
	n, err := conn.WriteToUDP(p, target)
	if err != nil {
		return n, err
	}
	return n, nil
}

func (u *UDP) Close() error {
	u.mu.Lock()
	conn := u.conn
	u.conn = nil
	u.state = StateClosed
	u.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

func (u *UDP) State() State {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

func (u *UDP) LocalAddr() string {
	u.mu.Lock()
	conn := u.conn
	u.mu.Unlock()
	if conn == nil {
		return ""
	}
	return conn.LocalAddr().String()
}

func (u *UDP) RemoteAddr() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.remote != nil {
		return u.remote.String()
	}
	if u.lastPeer != nil {
		return u.lastPeer.String()
	}
	return u.remoteSpec
}
