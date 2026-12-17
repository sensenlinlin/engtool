package link

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"sync"
	"time"
)

// ClientInfo is one connected TCP client of a TCPServer.
type ClientInfo struct {
	ID     int
	Remote string
	Since  time.Time
}

// TCPServerOptions configures the listener. OnData and OnClients are called
// from connection goroutines and must be safe for concurrent use.
type TCPServerOptions struct {
	Addr      string
	OnData    func(clientID int, remote string, data []byte)
	OnClients func(clients []ClientInfo, event string)
}

type serverClient struct {
	id     int
	conn   net.Conn
	remote string
	since  time.Time
	wmu    sync.Mutex
}

func (c *serverClient) write(data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.conn.Write(data)
	return err
}

// TCPServer accepts any number of clients on one port, tags what each
// sends with its client ID and can reply to one client or broadcast.
type TCPServer struct {
	opt TCPServerOptions

	mu      sync.Mutex
	ln      net.Listener
	clients map[int]*serverClient
	nextID  int
	state   State
	lastErr string
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewTCPServer returns a stopped server.
func NewTCPServer(opt TCPServerOptions) *TCPServer {
	return &TCPServer{opt: opt, clients: make(map[int]*serverClient), state: StateClosed, nextID: 1}
}

// Start listens on the configured address. It fails if already running.
func (s *TCPServer) Start() error {
	s.mu.Lock()
	if s.ln != nil {
		s.mu.Unlock()
		return errors.New("服务端已在运行")
	}
	ln, err := net.Listen("tcp", s.opt.Addr)
	if err != nil {
		s.state = StateError
		s.lastErr = err.Error()
		s.mu.Unlock()
		return fmt.Errorf("监听 %s 失败: %w", s.opt.Addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.ln = ln
	s.cancel = cancel
	s.state = StateListening
	s.lastErr = ""
	s.mu.Unlock()

	s.wg.Add(1)
	go s.acceptLoop(ctx, ln)
	return nil
}

// Stop closes the listener and every client connection.
func (s *TCPServer) Stop() {
	s.mu.Lock()
	cancel, ln := s.cancel, s.ln
	s.cancel, s.ln = nil, nil
	s.state = StateClosed
	clients := make([]*serverClient, 0, len(s.clients))
	for _, c := range s.clients {
		clients = append(clients, c)
	}
	s.clients = make(map[int]*serverClient)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range clients {
		_ = c.conn.Close()
	}
	s.wg.Wait()
	s.notifyClients("")
}

func (s *TCPServer) acceptLoop(ctx context.Context, ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.mu.Lock()
			s.lastErr = err.Error()
			s.mu.Unlock()
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		c := &serverClient{conn: conn, remote: conn.RemoteAddr().String(), since: time.Now()}
		s.mu.Lock()
		c.id = s.nextID
		s.nextID++
		s.clients[c.id] = c
		s.mu.Unlock()
		s.notifyClients("connect")

		s.wg.Add(1)
		go s.readLoop(c)
	}
}

func (s *TCPServer) readLoop(c *serverClient) {
	defer s.wg.Done()
	defer func() {
		_ = c.conn.Close()
		s.mu.Lock()
		delete(s.clients, c.id)
		s.mu.Unlock()
		s.notifyClients("disconnect")
	}()
	buf := make([]byte, 8192)
	for {
		n, err := c.conn.Read(buf)
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			if s.opt.OnData != nil {
				s.opt.OnData(c.id, c.remote, data)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				// A reset by peer is a normal disconnect; nothing else to do.
			}
			return
		}
	}
}

func (s *TCPServer) notifyClients(event string) {
	if s.opt.OnClients != nil {
		s.opt.OnClients(s.Clients(), event)
	}
}

// Clients lists connected clients, ordered by ID.
func (s *TCPServer) Clients() []ClientInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ClientInfo, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, ClientInfo{ID: c.id, Remote: c.remote, Since: c.since})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// State reports whether the server is listening.
func (s *TCPServer) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// LastError is the most recent accept error, if any.
func (s *TCPServer) LastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// Addr is the address actually bound, useful when listening on :0.
func (s *TCPServer) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return s.opt.Addr
	}
	return s.ln.Addr().String()
}

// Send writes data to one client (clientID > 0) or broadcasts to all
// connected clients (clientID == 0). It returns how many clients were written.
func (s *TCPServer) Send(clientID int, data []byte) (int, error) {
	s.mu.Lock()
	var targets []*serverClient
	if clientID == 0 {
		for _, c := range s.clients {
			targets = append(targets, c)
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].id < targets[j].id })
	} else if c, ok := s.clients[clientID]; ok {
		targets = append(targets, c)
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		if clientID == 0 {
			return 0, errors.New("当前没有已连接的客户端")
		}
		return 0, fmt.Errorf("客户端 #%d 不存在或已断开", clientID)
	}
	if len(data) == 0 {
		return 0, errors.New("发送内容为空")
	}
	var firstErr error
	sent := 0
	for _, c := range targets {
		if err := c.write(data); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		sent++
	}
	return sent, firstErr
}
