package ftpx

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseListing(t *testing.T) {
	unix := "drwxr-xr-x 2 ftp ftp 4096 Dec 18 12:00 docs\r\n" +
		"-rw-r--r-- 1 ftp ftp 1234 Dec 18 11:30 readme.md\r\n" +
		"-r-xr-xr-x 1 ftp ftp 42 Jan 02 2025 old file.bin\r\n"
	es := ParseListing(unix)
	if len(es) != 3 {
		t.Fatalf("unix entries = %d, want 3: %+v", len(es), es)
	}
	if !es[0].Dir || es[0].Name != "docs" {
		t.Errorf("entry 0 = %+v", es[0])
	}
	if es[1].Dir || es[1].Size != 1234 || es[1].Name != "readme.md" {
		t.Errorf("entry 1 = %+v", es[1])
	}
	if es[2].Name != "old file.bin" || es[2].Modified.Year() != 2025 {
		t.Errorf("entry 2 = %+v", es[2])
	}

	dos := "12-18-26  11:30AM       <DIR>          reports\r\n12-18-26  11:30AM                 2048 data.log\r\n"
	es = ParseListing(dos)
	if len(es) != 2 || !es[0].Dir || es[0].Name != "reports" || es[1].Dir || es[1].Size != 2048 || es[1].Name != "data.log" {
		t.Fatalf("dos entries = %+v", es)
	}

	mlsd := "type=dir;modify=20261218103000; docs\r\ntype=file;size=77;modify=20261218103100; a b.txt\r\n"
	es = ParseListing(mlsd)
	if len(es) != 2 || !es[0].Dir || es[0].Name != "docs" || es[1].Size != 77 || es[1].Name != "a b.txt" {
		t.Fatalf("mlsd entries = %+v", es)
	}
	if got := ParseListing("total 12\r\n"); len(got) != 0 {
		t.Errorf("garbage lines should be skipped, got %+v", got)
	}
}

// startTestServer brings up a server on an ephemeral loopback port.
func startTestServer(t *testing.T, opt ServerOptions) (*Server, string) {
	t.Helper()
	if opt.Addr == "" {
		opt.Addr = "127.0.0.1:0"
	}
	if opt.Root == "" {
		opt.Root = t.TempDir()
	}
	srv, err := StartServer(opt)
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, srv.Addr()
}

func dialLogin(t *testing.T, addr, user, pass string) *Client {
	t.Helper()
	c, err := Dial(addr, Options{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if err := c.Login(user, pass); err != nil {
		c.Close()
		t.Fatalf("Login: %v", err)
	}
	return c
}

func TestClientServerRoundTrip(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "welcome.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs []string
	_, addr := startTestServer(t, ServerOptions{Root: root, OnLog: func(l string) { logs = append(logs, l) }})

	var reqLog []string
	c, err := Dial(addr, Options{Log: func(l string) { reqLog = append(reqLog, l) }})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close()
	if err := c.Login("anonymous", "bench@example.com"); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if pwd, err := c.Pwd(); err != nil || pwd != "/" {
		t.Fatalf("Pwd = %q, %v", pwd, err)
	}

	entries, err := c.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "welcome.txt" || entries[0].Dir || entries[0].Size != 5 {
		t.Fatalf("initial list = %+v", entries)
	}

	if err := c.Mkdir("docs"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := c.Cwd("docs"); err != nil {
		t.Fatalf("Cwd: %v", err)
	}
	if pwd, _ := c.Pwd(); pwd != "/docs" {
		t.Fatalf("pwd after cwd = %q", pwd)
	}

	// Empty directory lists nothing.
	if es, err := c.List(""); err != nil || len(es) != 0 {
		t.Fatalf("empty dir list = %+v, %v", es, err)
	}

	payload := bytes.Repeat([]byte("EngTool FTP 0123456789\n"), 100)
	if n, err := c.Store("log file.txt", bytes.NewReader(payload)); err != nil || n != int64(len(payload)) {
		t.Fatalf("Store = %d, %v", n, err)
	}
	onDisk, err := os.ReadFile(filepath.Join(root, "docs", "log file.txt"))
	if err != nil || !bytes.Equal(onDisk, payload) {
		t.Fatalf("stored file mismatch: %v, %d bytes", err, len(onDisk))
	}
	if sz, err := c.Size("log file.txt"); err != nil || sz != int64(len(payload)) {
		t.Fatalf("Size = %d, %v", sz, err)
	}

	if err := c.Rename("log file.txt", "renamed.txt"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	var got bytes.Buffer
	if n, err := c.Retrieve("renamed.txt", &got); err != nil || n != int64(len(payload)) || !bytes.Equal(got.Bytes(), payload) {
		t.Fatalf("Retrieve = %d, %v, equal=%v", n, err, bytes.Equal(got.Bytes(), payload))
	}
	if es, err := c.List(""); err != nil || len(es) != 1 || es[0].Name != "renamed.txt" || es[0].Dir {
		t.Fatalf("list after rename = %+v, %v", es, err)
	}

	if err := c.Cwd(".."); err != nil {
		t.Fatalf("Cwd ..: %v", err)
	}
	if es, err := c.List(""); err != nil || len(es) != 2 || !es[0].Dir || es[0].Name != "docs" {
		t.Fatalf("root list = %+v, %v", es, err)
	}
	if err := c.Remove("docs/renamed.txt"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := c.RemoveDir("docs"); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatalf("docs should be gone, stat err = %v", err)
	}

	for _, l := range reqLog {
		if strings.Contains(l, "bench@example.com") {
			t.Errorf("password leaked into client log: %q", l)
		}
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "登录成功") || !strings.Contains(joined, "STOR") || strings.Contains(joined, "bench@example.com") {
		t.Errorf("server log unexpected: %q", joined)
	}
}

func TestServerAuthAndReadOnly(t *testing.T) {
	root := t.TempDir()
	_, addr := startTestServer(t, ServerOptions{Root: root, User: "bench", Pass: "s3cret"})

	// Wrong password is refused.
	c, err := Dial(addr, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login("bench", "wrong"); err == nil {
		t.Fatal("login with wrong password should fail")
	}
	c.Close()

	// Wrong user is refused.
	c, err = Dial(addr, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login("other", "s3cret"); err == nil {
		t.Fatal("login with wrong user should fail")
	}
	c.Close()

	// Correct credentials work.
	c = dialLogin(t, addr, "bench", "s3cret")
	defer c.Close()

	// Unauthenticated commands are refused.
	raw, err := Dial(addr, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, err := raw.cmd("PWD"); err != nil || code != 530 {
		t.Fatalf("PWD before login should be refused with 530, got %d, %v", code, err)
	}
	raw.Close()

	if _, err := c.Store("ok.txt", strings.NewReader("x")); err != nil {
		t.Fatalf("Store: %v", err)
	}

	// Read-only server refuses writes.
	roRoot := t.TempDir()
	_, roAddr := startTestServer(t, ServerOptions{Root: roRoot, ReadOnly: true})
	ro := dialLogin(t, roAddr, "anonymous", "")
	defer ro.Close()
	if _, err := ro.Store("no.txt", strings.NewReader("x")); err == nil {
		t.Fatal("Store on read-only server should fail")
	}
	if _, err := os.Stat(filepath.Join(roRoot, "no.txt")); !os.IsNotExist(err) {
		t.Fatalf("read-only store created a file: %v", err)
	}
	if err := ro.Mkdir("d"); err == nil {
		t.Fatal("Mkdir on read-only server should fail")
	}
	if err := ro.Remove("whatever"); err == nil {
		t.Fatal("Remove on read-only server should fail")
	}
	if es, err := ro.List(""); err != nil || len(es) != 0 {
		t.Fatalf("read-only list = %+v, %v", es, err)
	}
}

func TestServerSandboxEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(secret, []byte("top secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, addr := startTestServer(t, ServerOptions{Root: root})
	c := dialLogin(t, addr, "anonymous", "")
	defer c.Close()

	// Cwd with .. stays at the root.
	if err := c.Cwd("../../.."); err != nil {
		t.Logf("Cwd escape refused: %v", err)
	}
	if pwd, _ := c.Pwd(); pwd != "/" {
		t.Fatalf("escape changed cwd to %q", pwd)
	}
	// Retrieving outside the root must fail.
	if _, err := c.Retrieve("../secret.txt", &bytes.Buffer{}); err == nil {
		t.Fatal("Retrieve of file outside root should fail")
	}
	if _, err := c.Retrieve(secret, &bytes.Buffer{}); err == nil {
		t.Fatal("Retrieve of absolute path outside root should fail")
	}
	// ".." collapses inside the root: a store either fails or lands in the
	// root, never next to it.
	_, _ = c.Store("../evil.txt", strings.NewReader("bad"))
	if _, err := os.Stat(filepath.Join(parent, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("store escaped root: %v", err)
	}
	_, _ = c.Store("../../outside.txt", strings.NewReader("bad"))
	if _, err := os.Stat(filepath.Join(filepath.Dir(parent), "outside.txt")); !os.IsNotExist(err) {
		t.Fatalf("store escaped parent: %v", err)
	}
	// Backslash traversal must fail too.
	if err := c.Cwd(`..\..\Windows`); err == nil {
		if pwd, _ := c.Pwd(); strings.Contains(pwd, "..") || !strings.HasPrefix(pwd, "/") {
			t.Fatalf("backslash resolution escaped: %q", pwd)
		}
	}
}

func TestEPSVAndRawCommands(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, addr := startTestServer(t, ServerOptions{Root: root})
	c := dialLogin(t, addr, "anonymous", "")
	defer c.Close()

	code, msg, err := c.cmd("EPSV")
	if err != nil || code != 229 {
		t.Fatalf("EPSV = %d %q %v", code, msg, err)
	}
	port := epsvRe.FindStringSubmatch(msg)[1]
	if port == "" {
		t.Fatalf("EPSV response has no port: %q", msg)
	}
	code, msg, err = c.cmd("FEAT")
	if err != nil || code != 211 || !strings.Contains(msg, "EPSV") {
		t.Fatalf("FEAT = %d %q %v", code, msg, err)
	}
	code, msg, err = c.cmd("MLSD")
	if err != nil || code != 502 {
		t.Fatalf("unimplemented command should be 502, got %d %q %v", code, msg, err)
	}
	if err := c.Cwd("missing-dir"); err == nil {
		t.Fatal("Cwd into missing dir should fail")
	}
	if _, err := c.Retrieve("missing.txt", &bytes.Buffer{}); err == nil {
		t.Fatal("Retrieve of missing file should fail")
	}
}

func TestListingTimestamp(t *testing.T) {
	e := Entry{Name: "x.bin", Size: 9, Dir: false, Modified: time.Date(2026, 12, 18, 9, 5, 0, 0, time.Local), Mode: "rw-r--r--"}
	out := string(formatListing([]Entry{e}))
	if !strings.HasPrefix(out, "-rw-r--r-- 1 ftp ftp 9 Dec 18 09:05 x.bin") {
		t.Fatalf("listing line = %q", out)
	}
	parsed := ParseListing(out)
	if len(parsed) != 1 || parsed[0].Name != "x.bin" || parsed[0].Size != 9 || parsed[0].Modified.Month() != 12 {
		t.Fatalf("round trip = %+v", parsed)
	}
}

// progressSamples records every Progress callback pair in order.
type progressSamples struct {
	done, total []int64
}

func (s *progressSamples) add(done, total int64) {
	s.done = append(s.done, done)
	s.total = append(s.total, total)
}

// patternBytes builds deterministic, position-dependent content so a
// resumed transfer cannot pass by accident.
func patternBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i/251)
	}
	return b
}

func checkProgress(t *testing.T, name string, s progressSamples, wantTotal int64) {
	t.Helper()
	if len(s.done) < 2 {
		t.Fatalf("%s: progress fired %d times, want at least start and finish", name, len(s.done))
	}
	for i, total := range s.total {
		if total != wantTotal {
			t.Fatalf("%s: sample %d total = %d, want %d (all=%v)", name, i, total, wantTotal, s.total)
		}
	}
	for i := 1; i < len(s.done); i++ {
		if s.done[i] < s.done[i-1] {
			t.Fatalf("%s: progress went backwards: %v", name, s.done)
		}
	}
	last := len(s.done) - 1
	if s.done[0] != 0 && s.done[0] != wantTotal/2 {
		t.Errorf("%s: first sample done = %d, want 0 or resume offset", name, s.done[0])
	}
	if s.done[last] != wantTotal {
		t.Errorf("%s: final done = %d, want %d (all=%v)", name, s.done[last], wantTotal, s.done)
	}
}

func TestProgressAndResumeDownload(t *testing.T) {
	root := t.TempDir()
	_, addr := startTestServer(t, ServerOptions{Root: root})
	c := dialLogin(t, addr, "anonymous", "")
	defer c.Close()

	payload := patternBytes(256 * 1024)
	local := filepath.Join(t.TempDir(), "upload.bin")
	if err := os.WriteFile(local, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	// Upload with progress: total comes from the local file size.
	f, err := os.Open(local)
	if err != nil {
		t.Fatal(err)
	}
	var up progressSamples
	c.SetProgress(up.add)
	n, err := c.Store("big.bin", f)
	_ = f.Close()
	c.SetProgress(nil)
	if err != nil || n != int64(len(payload)) {
		t.Fatalf("Store = %d, %v", n, err)
	}
	checkProgress(t, "upload", up, int64(len(payload)))

	// Plain download still returns the whole file and reports full progress.
	var full bytes.Buffer
	var down progressSamples
	c.SetProgress(down.add)
	n, err = c.Retrieve("big.bin", &full)
	c.SetProgress(nil)
	if err != nil || n != int64(len(payload)) || !bytes.Equal(full.Bytes(), payload) {
		t.Fatalf("Retrieve = %d, %v, equal=%v", n, err, bytes.Equal(full.Bytes(), payload))
	}
	checkProgress(t, "download", down, int64(len(payload)))

	// Resume from 100 KiB: only the remainder arrives, and prefix+remainder
	// is byte-identical to the original upload.
	const have = 100 * 1024
	var rest bytes.Buffer
	var res progressSamples
	c.SetProgress(res.add)
	n, err = c.RetrieveResume("big.bin", &rest, have, int64(len(payload)))
	c.SetProgress(nil)
	if err != nil || n != int64(len(payload)-have) {
		t.Fatalf("RetrieveResume = %d, %v", n, err)
	}
	if !bytes.Equal(append(append([]byte(nil), payload[:have]...), rest.Bytes()...), payload) {
		t.Fatalf("resumed file differs from original (prefix %d + rest %d)", have, rest.Len())
	}
	if len(res.done) < 2 || res.done[0] != have || res.done[len(res.done)-1] != int64(len(payload)) {
		t.Fatalf("resume progress = %v, want first %d and last %d", res.done, have, len(payload))
	}
	for i, total := range res.total {
		if total != int64(len(payload)) {
			t.Fatalf("resume progress total[%d] = %d, want %d", i, total, len(payload))
		}
	}

	// With total = -1 the client asks the server with SIZE for the total.
	var rest2 bytes.Buffer
	var res2 progressSamples
	c.SetProgress(res2.add)
	n, err = c.RetrieveResume("big.bin", &rest2, have, -1)
	c.SetProgress(nil)
	if err != nil || n != int64(len(payload)-have) || !bytes.Equal(rest2.Bytes(), payload[have:]) {
		t.Fatalf("RetrieveResume with SIZE = %d, %v", n, err)
	}
	if res2.done[len(res2.done)-1] != int64(len(payload)) || res2.total[0] != int64(len(payload)) {
		t.Fatalf("SIZE-derived progress = done %v total %v", res2.done, res2.total)
	}

	// An unknown-size upload (non-seekable reader) still completes with
	// total -1 reported to the progress callback.
	var upUnknown progressSamples
	c.SetProgress(upUnknown.add)
	n, err = c.Store("stream.bin", io.NopCloser(bytes.NewReader(payload[:4096])))
	c.SetProgress(nil)
	if err != nil || n != 4096 {
		t.Fatalf("Store(reader) = %d, %v", n, err)
	}
	if len(upUnknown.done) == 0 || upUnknown.done[len(upUnknown.done)-1] != 4096 || upUnknown.total[0] != -1 {
		t.Fatalf("unknown-size progress = done %v total %v", upUnknown.done, upUnknown.total)
	}
}

func TestRestCommandErrors(t *testing.T) {
	root := t.TempDir()
	body := []byte("0123456789")
	if err := os.WriteFile(filepath.Join(root, "a.bin"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	_, addr := startTestServer(t, ServerOptions{Root: root})
	c := dialLogin(t, addr, "anonymous", "")
	defer c.Close()

	code, msg, err := c.cmd("FEAT")
	if err != nil || code != 211 || !strings.Contains(msg, "REST STREAM") {
		t.Fatalf("FEAT should advertise REST STREAM: %d %q %v", code, msg, err)
	}

	// Malformed or negative arguments are rejected with 501 and leave no
	// restart point behind.
	for _, arg := range []string{"-5", "abc", "1.5", "+3", "", "99999999999999999999999999", "10 20"} {
		code, msg, err := c.cmd("REST %s", arg)
		if err != nil || code != 501 {
			t.Errorf("REST %q = %d %q %v, want 501", arg, code, msg, err)
		}
		var got bytes.Buffer
		if _, err := c.Retrieve("a.bin", &got); err != nil || !bytes.Equal(got.Bytes(), body) {
			t.Errorf("after REST %q full retrieve = %q, %v", arg, got.Bytes(), err)
		}
	}

	// REST 4 then a plain RETR sends bytes 4..9, and the restart point is
	// one-shot: the next RETR is complete again.
	if code, msg, err := c.cmd("REST 4"); err != nil || code != 350 {
		t.Fatalf("REST 4 = %d %q %v", code, msg, err)
	}
	var part bytes.Buffer
	if _, err := c.Retrieve("a.bin", &part); err != nil || part.String() != "456789" {
		t.Fatalf("RETR after REST 4 = %q, %v", part.String(), err)
	}
	var again bytes.Buffer
	if _, err := c.Retrieve("a.bin", &again); err != nil || !bytes.Equal(again.Bytes(), body) {
		t.Fatalf("RETR after one-shot REST = %q, %v", again.Bytes(), err)
	}

	// REST at exactly the file size transfers zero bytes successfully.
	var empty bytes.Buffer
	if n, err := c.RetrieveResume("a.bin", &empty, int64(len(body)), int64(len(body))); err != nil || n != 0 || empty.Len() != 0 {
		t.Fatalf("REST at EOF = %d, %v, %q", n, err, empty.Bytes())
	}

	// An offset beyond the end is refused at RETR time (554) without
	// poisoning the session: a later full download works.
	if _, err := c.RetrieveResume("a.bin", &bytes.Buffer{}, int64(len(body))+1, int64(len(body))); err == nil || !strings.Contains(err.Error(), "554") {
		t.Fatalf("REST beyond EOF error = %v, want 554", err)
	}
	var after bytes.Buffer
	if _, err := c.Retrieve("a.bin", &after); err != nil || !bytes.Equal(after.Bytes(), body) {
		t.Fatalf("RETR after failed resume = %q, %v", after.Bytes(), err)
	}

	// A pending REST is dropped by STOR (upload append is not supported).
	if code, _, err := c.cmd("REST 3"); err != nil || code != 350 {
		t.Fatalf("REST 3 = %d, %v", code, err)
	}
	if _, err := c.Store("a.bin", strings.NewReader("new")); err != nil {
		t.Fatalf("Store: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "a.bin"))
	if err != nil || string(got) != "new" {
		t.Fatalf("STOR after REST = %q, %v; want fresh overwrite", got, err)
	}
}
