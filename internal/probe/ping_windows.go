//go:build windows

package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	iphlpapiDLL    = syscall.NewLazyDLL("iphlpapi.dll")
	procIcmpCreate = iphlpapiDLL.NewProc("IcmpCreateFile")
	procIcmpSend   = iphlpapiDLL.NewProc("IcmpSendEcho")
	procIcmpClose  = iphlpapiDLL.NewProc("IcmpCloseHandle")
)

// pingWindowsICMP sends one echo request through IcmpSendEcho. handled is
// false only when the ICMP API itself cannot be opened (then the caller
// falls back to pro-bing or the hidden ping.exe); otherwise err carries the
// outcome, including timeouts, so no fallback runs and no window flashes.
func pingWindowsICMP(host string, timeout time.Duration) (d time.Duration, err error, handled bool) {
	handle, _, _ := procIcmpCreate.Call()
	if handle == 0 || handle == ^uintptr(0) {
		return 0, nil, false
	}
	defer procIcmpClose.Call(handle)

	ip4 := net.ParseIP(host).To4()
	if ip4 == nil {
		ctx, cancel := context.WithTimeout(context.Background(), timeout+2*time.Second)
		defer cancel()
		ips, rerr := net.DefaultResolver.LookupIP(ctx, "ip4", host)
		if rerr != nil || len(ips) == 0 {
			return 0, fmt.Errorf("无法解析主机名"), true
		}
		ip4 = ips[0].To4()
		if ip4 == nil {
			return 0, fmt.Errorf("无法解析主机名"), true
		}
	}

	// inet_addr byte order: first octet in the lowest byte on little-endian.
	dst := uint32(ip4[0]) | uint32(ip4[1])<<8 | uint32(ip4[2])<<16 | uint32(ip4[3])<<24
	payload := []byte("engtool!")
	reply := make([]byte, 256)
	ms := uint32(timeout / time.Millisecond)
	if ms < 100 {
		ms = 100
	}
	r1, _, _ := procIcmpSend.Call(
		handle,
		uintptr(dst),
		uintptr(unsafe.Pointer(&payload[0])),
		uintptr(len(payload)),
		0,
		uintptr(unsafe.Pointer(&reply[0])),
		uintptr(len(reply)),
		uintptr(ms),
	)
	runtime.KeepAlive(payload)
	runtime.KeepAlive(reply)
	if r1 == 0 {
		return 0, fmt.Errorf("超时"), true
	}
	// ICMP_ECHO_REPLY starts with Address, Status, RoundTripTime.
	status := binary.LittleEndian.Uint32(reply[4:8])
	if status == 0 {
		rtt := binary.LittleEndian.Uint32(reply[8:12])
		return time.Duration(rtt) * time.Millisecond, nil, true
	}
	switch status {
	case 11002, 11003, 11005: // net / host / port unreachable
		return 0, fmt.Errorf("目标不可达"), true
	case 11010: // IP_REQ_TIMED_OUT
		return 0, fmt.Errorf("超时"), true
	default:
		return 0, fmt.Errorf("ICMP 状态 %d", status), true
	}
}
