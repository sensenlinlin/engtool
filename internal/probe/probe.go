// Package probe finds hosts on the LAN and checks reachability: ICMP
// ping, TCP port probes (the "telnet" check) and subnet sweeps that
// combine both, plus local interface discovery to suggest the subnet.
package probe

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	probing "github.com/prometheus-community/pro-bing"

	"atomgit.com/sensenlin91/engtool/internal/codec"
)

// Host is one discovered device.
type Host struct {
	IP        string
	Alive     bool
	Latency   time.Duration
	Hostname  string
	OpenPorts []int
}

// ScanOptions controls a subnet sweep.
type ScanOptions struct {
	Ports       []int         // TCP ports to probe for every host
	Timeout     time.Duration // per host ping / per port dial; default 600ms
	UsePing     bool          // ICMP first, then ports
	Concurrency int           // hosts probed at once; default 48
	MaxHosts    int           // safety cap; default 1024
	OnHost      func(Host)    // called for each discovered host as it is found
	OnProgress  func(done, total int)
}

// LocalCIDRs lists the IPv4 subnets of the up, non-loopback interfaces,
// e.g. ["192.168.1.0/24"].
func LocalCIDRs() []string {
	list, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, iface := range list {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			ones, bits := ipNet.Mask.Size()
			if bits != 32 {
				continue
			}
			// Big corporate subnets are narrowed to /24 for scanning.
			if ones < 24 {
				ones = 24
				ip4 = ip4.Mask(net.CIDRMask(ones, 32))
			}
			cidr := fmt.Sprintf("%s/%d", ip4.String(), ones)
			if !seen[cidr] {
				seen[cidr] = true
				out = append(out, cidr)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ParsePorts reads "80,443, 502-504" into a deduplicated sorted list.
func ParsePorts(s string) []int {
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		if p >= 1 && p <= 65535 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if i := strings.IndexByte(part, '-'); i > 0 {
			lo, e1 := strconv.Atoi(part[:i])
			hi, e2 := strconv.Atoi(part[i+1:])
			if e1 == nil && e2 == nil && lo <= hi {
				for p := lo; p <= hi && p-lo < 1024; p++ {
					add(p)
				}
			}
			continue
		}
		if p, err := strconv.Atoi(part); err == nil {
			add(p)
		}
	}
	sort.Ints(out)
	return out
}

// HostsInCIDR enumerates the usable addresses of an IPv4 CIDR, skipping
// the network and broadcast addresses for prefixes shorter than /31.
func HostsInCIDR(cidr string) ([]string, error) {
	ip, ipNet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return nil, fmt.Errorf("网段格式无效 %q，应类似 192.168.1.0/24", cidr)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return nil, fmt.Errorf("仅支持 IPv4 网段: %q", cidr)
	}
	ones, bits := ipNet.Mask.Size()
	if bits != 32 {
		return nil, fmt.Errorf("仅支持 IPv4 网段: %q", cidr)
	}
	base := ip4.Mask(ipNet.Mask)
	u := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	hostBits := uint32(32 - ones)
	var count uint64
	if hostBits >= 31 {
		count = 1 << 31
	} else {
		count = 1 << hostBits
	}
	start, end := u, u+uint32(count-1)
	if ones <= 30 {
		start++
		end--
	}
	out := make([]string, 0, end-start+1)
	for v := start; ; v++ {
		out = append(out, net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v)).String())
		if v == end {
			break
		}
	}
	return out, nil
}

// Scan sweeps cidr. A host counts as alive when ping succeeds or at least
// one of opt.Ports accepts a connection.
func Scan(ctx context.Context, cidr string, opt ScanOptions) ([]Host, error) {
	ips, err := HostsInCIDR(cidr)
	if err != nil {
		return nil, err
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 600 * time.Millisecond
	}
	if opt.Concurrency <= 0 {
		opt.Concurrency = 48
	}
	if opt.MaxHosts <= 0 {
		opt.MaxHosts = 1024
	}
	if len(ips) > opt.MaxHosts {
		ips = ips[:opt.MaxHosts]
	}

	jobs := make(chan string)
	var mu sync.Mutex
	var hosts []Host
	var done atomic.Int64
	total := len(ips)

	workers := opt.Concurrency
	if workers > total {
		workers = total
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				if ctx.Err() != nil {
					return
				}
				h := probeHost(ctx, ip, opt)
				d := int(done.Add(1))
				if h.Alive {
					mu.Lock()
					hosts = append(hosts, h)
					mu.Unlock()
					if opt.OnHost != nil {
						opt.OnHost(h)
					}
				}
				if opt.OnProgress != nil {
					opt.OnProgress(d, total)
				}
			}
		}()
	}
	for _, ip := range ips {
		select {
		case jobs <- ip:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()

	sort.Slice(hosts, func(i, j int) bool {
		a := net.ParseIP(hosts[i].IP).To4()
		b := net.ParseIP(hosts[j].IP).To4()
		if a == nil || b == nil {
			return hosts[i].IP < hosts[j].IP
		}
		return string(a) < string(b)
	})
	return hosts, nil
}

func probeHost(ctx context.Context, ip string, opt ScanOptions) Host {
	h := Host{IP: ip}
	if opt.UsePing {
		if d, err := Ping(ctx, ip, opt.Timeout); err == nil {
			h.Alive = true
			h.Latency = d
		}
	}
	if len(opt.Ports) > 0 {
		for _, port := range opt.Ports {
			if ctx.Err() != nil {
				break
			}
			r := ProbeTCP(ctx, ip, port, opt.Timeout)
			if r.Open {
				h.OpenPorts = append(h.OpenPorts, port)
				if !h.Alive || h.Latency == 0 {
					h.Latency = r.Latency
				}
				h.Alive = true
			}
		}
	}
	if h.Alive {
		h.Hostname = reverseLookup(ip)
	}
	return h
}

func reverseLookup(ip string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	names, err := net.DefaultResolver.LookupAddr(ctx, ip)
	if err != nil || len(names) == 0 {
		return ""
	}
	return strings.TrimSuffix(names[0], ".")
}

// Ping sends one ICMP echo request. It prefers pro-bing's unprivileged
// mode and falls back to the system ping command where raw ICMP needs
// elevation (common on Windows without administrator rights).
func Ping(ctx context.Context, host string, timeout time.Duration) (time.Duration, error) {
	if timeout <= 0 {
		timeout = time.Second
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return 0, fmt.Errorf("目标地址为空")
	}
	p := probing.New(host)
	p.Timeout = timeout
	p.Count = 1
	p.SetPrivileged(false)
	done := make(chan error, 1)
	runCtx, cancel := context.WithTimeout(ctx, timeout+2*time.Second)
	defer cancel()
	go func() { done <- p.RunWithContext(runCtx) }()
	select {
	case err := <-done:
		if err == nil {
			st := p.Statistics()
			if st != nil && st.PacketsRecv > 0 && len(st.Rtts) > 0 {
				return st.Rtts[0], nil
			}
		}
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(timeout + 2*time.Second):
	}
	return pingCommand(ctx, host, timeout)
}

var pingTimeRE = regexp.MustCompile(`(?i)(?:time|时间|tempo|temps|zeit|время)\s*[=<]\s*([0-9]+(?:\.[0-9]+)?)\s*ms`)

func pingCommand(ctx context.Context, host string, timeout time.Duration) (time.Duration, error) {
	ms := int(timeout / time.Millisecond)
	if ms < 100 {
		ms = 100
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "ping", "-n", "1", "-w", strconv.Itoa(ms), host)
	} else {
		secs := int((timeout + time.Second - 1) / time.Second)
		cmd = exec.CommandContext(ctx, "ping", "-c", "1", "-W", strconv.Itoa(secs), host)
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout+2*time.Second)
	defer cancel()
	cmd = exec.CommandContext(runCtx, cmd.Path, cmd.Args[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return 0, fmt.Errorf("超时")
		}
		return 0, fmt.Errorf("无响应")
	}
	text := decodeConsole(out)
	if m := pingTimeRE.FindStringSubmatch(text); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			return time.Duration(v * float64(time.Millisecond)), nil
		}
	}
	if strings.Contains(text, "TTL=") || strings.Contains(strings.ToUpper(text), "TTL=") {
		return 0, nil
	}
	return 0, fmt.Errorf("无响应")
}

// decodeConsole converts bytes from a localised Windows console (GBK or
// UTF-8 depending on the code page) to something the latency regex reads.
// The regex's "时间=" keywords may be unreadable, but "time=" / "TTL="
// are ASCII in every locale that prints them; a missing match still means
// the host answered when exit status was 0.
func decodeConsole(b []byte) string {
	return strings.ToValidUTF8(string(b), "?")
}

// PortResult is the outcome of a TCP port probe.
type PortResult struct {
	Open    bool
	Latency time.Duration
	Banner  string
	Err     error
}

// ProbeTCP checks whether host:port accepts a TCP connection (the
// connectivity half of a "telnet host port" check). It does not wait for
// the service to greet, so scanning stays fast.
func ProbeTCP(ctx context.Context, host string, port int, timeout time.Duration) PortResult {
	return probeTCP(ctx, host, port, timeout, false)
}

func probeTCP(ctx context.Context, host string, port int, timeout time.Duration, readBanner bool) PortResult {
	if timeout <= 0 {
		timeout = 600 * time.Millisecond
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return PortResult{Err: fmt.Errorf("目标地址为空")}
	}
	if port < 1 || port > 65535 {
		return PortResult{Err: fmt.Errorf("端口无效: %d", port)}
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	d := net.Dialer{Timeout: timeout}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return PortResult{Err: err}
	}
	defer conn.Close()
	res := PortResult{Open: true, Latency: time.Since(start)}
	if readBanner {
		_ = conn.SetReadDeadline(time.Now().Add(350 * time.Millisecond))
		buf := make([]byte, 512)
		n, _ := conn.Read(buf)
		if n > 0 {
			res.Banner = codec.EncodeASCII(buf[:n])
		}
	}
	return res
}

// Telnet dials host:port (23 when port <= 0), waits a moment for a banner
// as an interactive telnet client would, and describes the result in one line.
func Telnet(ctx context.Context, host string, port int, timeout time.Duration) (string, PortResult) {
	if port <= 0 {
		port = 23
	}
	r := probeTCP(ctx, host, port, timeout, true)
	if !r.Open {
		msg := "不可达"
		if r.Err != nil {
			msg += ": " + r.Err.Error()
		}
		return msg, r
	}
	msg := fmt.Sprintf("%s:%d 端口开放（%s）", host, port, r.Latency.Round(time.Millisecond))
	if r.Banner != "" {
		msg += " 首包: " + r.Banner
	}
	return msg, r
}
