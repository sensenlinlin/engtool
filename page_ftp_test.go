package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/proto/ftpx"
)

// waitFTPIdle blocks until the client page has no operation in flight and
// returns the final status message and error text.
func waitFTPIdle(t *testing.T, p *ftpClientPage) (msg, lastErr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		busy, m, e := p.busy, p.msg, p.lastErr
		p.mu.Unlock()
		if !busy {
			return m, e
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.mu.Lock()
	m, e := p.msg, p.lastErr
	p.mu.Unlock()
	t.Fatalf("FTP operation did not finish in time (msg=%q err=%q)", m, e)
	return "", ""
}

func ftpPattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i/251)
	}
	return b
}

func TestProgressFormatting(t *testing.T) {
	if got := progressLabel(100*1024, 256*1024); got != "100.0 KB / 256.0 KB · 39%" {
		t.Errorf("progressLabel = %q", got)
	}
	if got := progressLabel(512, 0); got != "已传 512 B" {
		t.Errorf("unknown total label = %q", got)
	}
	if got := progressLabel(300, 256); !strings.Contains(got, "100%") {
		t.Errorf("over-run label = %q", got)
	}
	if progressFraction(0, 0) >= 0 {
		t.Errorf("unknown total should be indeterminate (negative)")
	}
	if f := progressFraction(256, 256); f != 1 {
		t.Errorf("fraction at end = %v", f)
	}
	if f := progressFraction(0, 100); f != 0 {
		t.Errorf("fraction at start = %v", f)
	}
}

// TestFTPClientPageProgressAndResume drives the FTP client page against the
// built-in server: upload with progress, full download, and a resumed
// download from a partial local file, checking the 1180x740 minimum view.
func TestFTPClientPageProgressAndResume(t *testing.T) {
	payload := ftpPattern(256 * 1024)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "firmware.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := ftpx.StartServer(ftpx.ServerOptions{Addr: "127.0.0.1:0", Root: root})
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer srv.Close()
	host, port, _ := net.SplitHostPort(srv.Addr())

	a := newApp()
	tt := ui.NewTester(a.view, 1180, 740)
	a.page = "ftpclient"
	tt.Frame()
	p := a.ftpClient
	p.host, p.port = host, port
	p.toggleConnect(a)
	if _, lerr := waitFTPIdle(t, p); lerr != "" {
		t.Fatalf("connect failed: %s", lerr)
	}
	p.mu.Lock()
	connected := p.connected
	p.mu.Unlock()
	if !connected {
		t.Fatal("client page did not connect to the built-in server")
	}
	defer func() {
		p.toggleConnect(a)
		waitFTPIdle(t, p)
	}()

	// Upload a 200 KiB file and check the success message carries the size.
	upBody := ftpPattern(200 * 1024)
	upPath := filepath.Join(t.TempDir(), "report.bin")
	if err := os.WriteFile(upPath, upBody, 0o644); err != nil {
		t.Fatal(err)
	}
	p.localPath = upPath
	p.upload(a)
	msg, lastErr := waitFTPIdle(t, p)
	if lastErr != "" {
		t.Fatalf("upload failed: %s", lastErr)
	}
	if !strings.Contains(msg, "已上传 200.0 KB") || !strings.Contains(msg, "204800 字节") {
		t.Errorf("upload msg = %q", msg)
	}
	onDisk, err := os.ReadFile(filepath.Join(root, "report.bin"))
	if err != nil || string(onDisk) != string(upBody) {
		t.Fatalf("uploaded file mismatch: %v (%d bytes)", err, len(onDisk))
	}
	tt.Frame()
	if !tt.HasText("已上传 200.0 KB") {
		t.Errorf("upload result not visible: %q", tt.Texts())
	}

	entry := ftpx.Entry{Name: "firmware.bin", Size: int64(len(payload))}

	// Fresh download into an empty target.
	save1 := filepath.Join(t.TempDir(), "firmware.bin")
	p.savePath = save1
	p.downloadEntry(a, entry)
	msg, lastErr = waitFTPIdle(t, p)
	if lastErr != "" {
		t.Fatalf("download failed: %s", lastErr)
	}
	if !strings.Contains(msg, "已下载 256.0 KB") || strings.Contains(msg, "续传") {
		t.Errorf("fresh download msg = %q", msg)
	}
	got1, err := os.ReadFile(save1)
	if err != nil || string(got1) != string(payload) {
		t.Fatalf("fresh download mismatch: %v (%d bytes)", err, len(got1))
	}

	// A partial local file (100 KiB) resumes with REST and ends identical.
	const have = 100 * 1024
	save2 := filepath.Join(t.TempDir(), "firmware.bin")
	if err := os.WriteFile(save2, payload[:have], 0o644); err != nil {
		t.Fatal(err)
	}
	p.savePath = save2
	p.downloadEntry(a, entry)
	msg, lastErr = waitFTPIdle(t, p)
	if lastErr != "" {
		t.Fatalf("resume download failed: %s", lastErr)
	}
	if !strings.Contains(msg, "已下载 256.0 KB") || !strings.Contains(msg, "续传 159744 字节") || !strings.Contains(msg, "自偏移 102400") {
		t.Errorf("resume msg = %q", msg)
	}
	got2, err := os.ReadFile(save2)
	if err != nil || string(got2) != string(payload) {
		t.Fatalf("resumed download mismatch: %v (%d bytes)", err, len(got2))
	}
	p.mu.Lock()
	logs := strings.Join(p.logs, "\n")
	p.mu.Unlock()
	if !strings.Contains(logs, "从偏移 102400 续传") {
		t.Errorf("log missing resume offset: %s", logs)
	}
	if !strings.Contains(logs, "REST 102400") || !strings.Contains(logs, "350") {
		t.Errorf("log missing REST exchange: %s", logs)
	}
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "PASS ") && !strings.Contains(line, "PASS ***") {
			t.Errorf("password leaked into log: %q", line)
		}
	}

	// A file that already matches the remote size is re-downloaded whole.
	save3 := filepath.Join(t.TempDir(), "firmware.bin")
	if err := os.WriteFile(save3, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	p.savePath = save3
	p.downloadEntry(a, entry)
	msg, lastErr = waitFTPIdle(t, p)
	if lastErr != "" || strings.Contains(msg, "续传") {
		t.Fatalf("complete local file should not resume: msg=%q err=%q", msg, lastErr)
	}
	if got3, _ := os.ReadFile(save3); string(got3) != string(payload) {
		t.Fatalf("complete local file re-download mismatch (%d bytes)", len(got3))
	}

	// The progress row renders at the 1180x740 minimum without clipping the
	// label, and switches to indeterminate when the total is unknown.
	p.mu.Lock()
	p.progOn, p.progDone, p.progTotal = true, have, int64(len(payload))
	p.mu.Unlock()
	tt.Frame()
	if !tt.HasText("传输进度") {
		t.Errorf("progress row missing: %q", tt.Texts())
	}
	if !tt.HasText("100.0 KB / 256.0 KB · 39%") {
		t.Errorf("progress label missing: %q", tt.Texts())
	}
	p.mu.Lock()
	p.progDone, p.progTotal = 4096, 0
	p.mu.Unlock()
	tt.Frame()
	if !tt.HasText("已传 4.0 KB") {
		t.Errorf("unknown-total label missing: %q", tt.Texts())
	}
	p.mu.Lock()
	p.progOn, p.progDone, p.progTotal = false, 0, 0
	p.mu.Unlock()
	tt.Frame()
	if !tt.HasText("断点续传") {
		t.Errorf("resume hint note missing: %q", tt.Texts())
	}
}

// TestFTPDownloadResumeRefused verifies that when the server refuses REST
// the page falls back to a whole-file download instead of leaving a
// truncated file behind.
func TestFTPDownloadResumeFallback(t *testing.T) {
	payload := ftpPattern(64 * 1024)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "data.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	// A fake server that accepts login/LIST-free flow but answers 502 to
	// every REST, like a server without resume support.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go serveNoRest(conn, payload)
		}
	}()

	a := newApp()
	p := newFTPClientPage(a)
	c, err := ftpx.Dial(ln.Addr().String(), ftpx.Options{})
	if err != nil {
		t.Fatalf("dial fake server: %v", err)
	}
	if err := c.Login("anonymous", ""); err != nil {
		t.Fatalf("login fake server: %v", err)
	}
	p.client = c
	p.connected = true
	defer c.Close()

	save := filepath.Join(t.TempDir(), "data.bin")
	const have = 16 * 1024
	if err := os.WriteFile(save, payload[:have], 0o644); err != nil {
		t.Fatal(err)
	}
	p.savePath = save
	p.downloadEntry(a, ftpx.Entry{Name: "data.bin", Size: int64(len(payload))})
	msg, lastErr := waitFTPIdle(t, p)
	if lastErr != "" {
		t.Fatalf("fallback download failed: %s", lastErr)
	}
	if strings.Contains(msg, "续传") {
		t.Errorf("fallback msg should not claim resume: %q", msg)
	}
	got, err := os.ReadFile(save)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("fallback download mismatch: %v (%d bytes)", err, len(got))
	}
	p.mu.Lock()
	logs := strings.Join(p.logs, "\n")
	p.mu.Unlock()
	if !strings.Contains(logs, "改为完整下载") {
		t.Errorf("fallback not logged: %s", logs)
	}
}

// serveNoRest is a minimal passive-mode FTP responder that serves one file,
// rejects REST with 502 and supports SIZE, PASV, RETR and QUIT.
func serveNoRest(conn net.Conn, payload []byte) {
	defer conn.Close()
	fmt.Fprint(conn, "220 fake ready\r\n")
	var dataLn net.Listener
	for {
		buf := make([]byte, 1024)
		n, err := conn.Read(buf)
		if err != nil {
			break
		}
		line := strings.TrimSpace(string(buf[:n]))
		cmd := strings.ToUpper(strings.Fields(line + " x")[0])
		switch cmd {
		case "USER":
			fmt.Fprint(conn, "331 password please\r\n")
		case "PASS":
			fmt.Fprint(conn, "230 logged in\r\n")
		case "TYPE":
			fmt.Fprint(conn, "200 type set\r\n")
		case "SIZE":
			fmt.Fprintf(conn, "213 %d\r\n", len(payload))
		case "REST":
			fmt.Fprint(conn, "502 REST not supported\r\n")
		case "PASV":
			if dataLn != nil {
				dataLn.Close()
			}
			ln, lerr := net.Listen("tcp", "127.0.0.1:0")
			if lerr != nil {
				fmt.Fprint(conn, "425 no data port\r\n")
				continue
			}
			dataLn = ln
			port := ln.Addr().(*net.TCPAddr).Port
			fmt.Fprintf(conn, "227 Entering Passive Mode (127,0,0,1,%d,%d)\r\n", port/256, port%256)
		case "RETR":
			fmt.Fprint(conn, "150 opening data connection\r\n")
			dc, aerr := dataLn.Accept()
			if aerr == nil {
				_, _ = dc.Write(payload)
				_ = dc.Close()
			}
			fmt.Fprint(conn, "226 transfer complete\r\n")
		case "QUIT":
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			fmt.Fprint(conn, "502 not implemented\r\n")
		}
	}
}
