// Package link is the transport layer of EngTool: one small interface
// (Open, Read, Write, Close, State) implemented by the serial port, the
// TCP client, the UDP socket and, for listening, the TCP server.
package link

import (
	"context"
	"errors"
)

// State is where a link is in its lifecycle.
type State int

const (
	StateClosed State = iota
	StateConnecting
	StateOnline
	StateError
	StateListening
)

func (s State) String() string {
	switch s {
	case StateConnecting:
		return "连接中"
	case StateOnline:
		return "在线"
	case StateError:
		return "故障"
	case StateListening:
		return "监听中"
	default:
		return "未连接"
	}
}

// Link is one bidirectional byte stream.
type Link interface {
	// Name is a short human name, e.g. "串口 COM3" or "TCP 192.168.1.10:502".
	Name() string
	// Open starts a new connection (or reopens after Close). Open may be
	// called again after a failure or a Close, which is what reconnecting uses.
	Open(ctx context.Context) error
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close() error
	State() State
	LocalAddr() string
	RemoteAddr() string
}

var (
	// ErrNotConnected is returned when writing to a link that is not open.
	ErrNotConnected = errors.New("link is not connected")
	// ErrClosed is returned for operations on a closed link.
	ErrClosed = errors.New("link is closed")
)
