package probe

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestParsePorts(t *testing.T) {
	got := ParsePorts("80, 443 502-504;80,0,70000,abc")
	want := []int{80, 443, 502, 503, 504}
	if len(got) != len(want) {
		t.Fatalf("ParsePorts = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ParsePorts = %v, want %v", got, want)
		}
	}
}

func TestHostsInCIDR(t *testing.T) {
	hosts, err := HostsInCIDR("192.168.1.0/30")
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0] != "192.168.1.1" || hosts[1] != "192.168.1.2" {
		t.Fatalf("hosts = %v", hosts)
	}
	hosts, err = HostsInCIDR("10.0.0.5/32")
	if err != nil || len(hosts) != 1 || hosts[0] != "10.0.0.5" {
		t.Fatalf("/32 hosts = %v, %v", hosts, err)
	}
	if _, err := HostsInCIDR("not-a-cidr"); err == nil {
		t.Error("bad cidr should fail")
	}
	if _, err := HostsInCIDR("2001:db8::/120"); err == nil {
		t.Error("ipv6 should be rejected")
	}
}

func TestProbeTCPAndScan(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 hello\r\n"))
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	if r := ProbeTCP(context.Background(), "127.0.0.1", port, time.Second); !r.Open {
		t.Fatalf("open port %d reported closed: %v", port, r.Err)
	}
	// Find a port that is closed.
	closedLn, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()
	if r := ProbeTCP(context.Background(), "127.0.0.1", closedPort, 300*time.Millisecond); r.Open {
		t.Fatalf("closed port %d reported open", closedPort)
	}

	msg, res := Telnet(context.Background(), "127.0.0.1", port, time.Second)
	if !res.Open || res.Banner == "" || msg == "" {
		t.Fatalf("telnet probe: %q %+v", msg, res)
	}

	// Sweep a /30 around loopback: only 127.0.0.1 is listening on port.
	hosts, err := Scan(context.Background(), "127.0.0.1/32", ScanOptions{
		Ports:   []int{port},
		Timeout: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].IP != "127.0.0.1" || len(hosts[0].OpenPorts) != 1 {
		t.Fatalf("scan hosts = %+v", hosts)
	}
}

func TestPingLoopback(t *testing.T) {
	d, err := Ping(context.Background(), "127.0.0.1", time.Second)
	if err != nil {
		t.Skipf("ping unavailable in this environment: %v", err)
	}
	if d < 0 {
		t.Errorf("negative latency %v", d)
	}
}

func TestLocalCIDRs(t *testing.T) {
	// Only asserts it doesn't crash or return garbage; a sandbox may have
	// no usable interface.
	for _, c := range LocalCIDRs() {
		if _, _, err := net.ParseCIDR(c); err != nil {
			t.Errorf("bad cidr %q: %v", c, err)
		}
	}
}
