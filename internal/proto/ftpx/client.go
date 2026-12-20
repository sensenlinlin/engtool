package ftpx

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrBusy marks an operation refused because the client was closed or
// another control exchange is in flight.
var ErrBusy = errors.New("FTP 客户端正忙")

var (
	pasvRe = regexp.MustCompile(`\((\d+),(\d+),(\d+),(\d+),(\d+),(\d+)\)`)
	epsvRe = regexp.MustCompile(`\(\|\|\|(\d+)\|\)`)
)

// Options configures Dial.
type Options struct {
	Timeout time.Duration
	// Log receives human-readable request/response lines, e.g.
	// "→ USER anonymous" and "← 331 ...", as they happen.
	Log func(line string)
}

// Progress reports transfer progress: done bytes are in place on the
// receiving side (including any resume offset) out of total bytes; total is
// -1 when the size is unknown. It fires once before the first byte, at most
// about 20 times per second while data flows, and once when the transfer
// ends (successfully or not).
type Progress func(done, total int64)

// progressInterval throttles Progress callbacks during a transfer.
const progressInterval = 50 * time.Millisecond

// progressMeter counts transferred bytes and feeds a Progress callback.
type progressMeter struct {
	cb    Progress
	base  int64 // bytes already present before this transfer (resume offset)
	total int64
	done  int64
	last  time.Time
}

func newProgressMeter(cb Progress, base, total int64) *progressMeter {
	m := &progressMeter{cb: cb, base: base, total: total}
	m.emit()
	return m
}

func (m *progressMeter) emit() {
	if m.cb != nil {
		m.last = time.Now()
		m.cb(m.base+m.done, m.total)
	}
}

func (m *progressMeter) add(n int64) {
	m.done += n
	if m.cb != nil && time.Since(m.last) >= progressInterval {
		m.emit()
	}
}

func (m *progressMeter) finish() { m.emit() }

// progressWriter wraps a destination and counts written bytes.
type progressWriter struct {
	w io.Writer
	m *progressMeter
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.m.add(int64(n))
	}
	return n, err
}

// progressReader wraps a source and counts read bytes.
type progressReader struct {
	r io.Reader
	m *progressMeter
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.m.add(int64(n))
	}
	return n, err
}

// readerSize returns the number of bytes left in r when it is seekable
// (for example an *os.File), or -1 otherwise. The position is restored.
func readerSize(r io.Reader) int64 {
	s, ok := r.(io.Seeker)
	if !ok {
		return -1
	}
	cur, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return -1
	}
	end, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return -1
	}
	if _, err := s.Seek(cur, io.SeekStart); err != nil {
		return -1
	}
	if end < cur {
		return 0
	}
	return end - cur
}

// Client is one FTP control connection. Methods are not safe for
// concurrent use except Close, which unblocks a running transfer.
type Client struct {
	addr string
	opt  Options

	mu       sync.Mutex
	conn     net.Conn
	r        *bufio.Reader
	closed   bool
	progress Progress
}

// SetProgress installs (or clears, with nil) the callback that receives
// transfer progress for later Retrieve/Store calls. The callback runs on
// the transfer's goroutine and may be called from any goroutine-safe code.
func (c *Client) SetProgress(fn Progress) {
	c.mu.Lock()
	c.progress = fn
	c.mu.Unlock()
}

func (c *Client) progressFn() Progress {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.progress
}

// Dial opens the control connection and waits for the 220 greeting.
func Dial(addr string, opt Options) (*Client, error) {
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	c := &Client{addr: addr, opt: opt, conn: conn, r: bufio.NewReader(conn)}
	conn.SetDeadline(time.Now().Add(timeout))
	code, msg, err := c.readResp()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("读取 FTP 欢迎信息失败: %w", err)
	}
	if code != 220 {
		conn.Close()
		return nil, fmt.Errorf("FTP 服务未就绪: %d %s", code, msg)
	}
	conn.SetDeadline(time.Time{})
	return c, nil
}

func (c *Client) logf(format string, args ...any) {
	if c.opt.Log != nil {
		c.opt.Log(fmt.Sprintf(format, args...))
	}
}

// Close closes the control connection (sending QUIT when possible).
func (c *Client) Close() error {
	c.mu.Lock()
	conn, closed := c.conn, c.closed
	c.closed = true
	c.mu.Unlock()
	if closed || conn == nil {
		return nil
	}
	_, _ = conn.Write([]byte("QUIT\r\n"))
	c.logf("→ QUIT")
	return conn.Close()
}

func (c *Client) readResp() (int, string, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		if line == "" {
			return 0, "", err
		}
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) < 3 {
		return 0, "", fmt.Errorf("FTP 响应格式错误: %q", line)
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		return 0, "", fmt.Errorf("FTP 响应格式错误: %q", line)
	}
	msg := strings.TrimSpace(line[3:])
	if len(line) > 3 && line[3] == '-' {
		prefix := line[:3] + " "
		for {
			l, rerr := c.r.ReadString('\n')
			if rerr != nil {
				return code, msg, rerr
			}
			l = strings.TrimRight(l, "\r\n")
			if strings.HasPrefix(l, prefix) {
				if rest := strings.TrimSpace(l[4:]); rest != "" {
					msg += "\n" + rest
				}
				break
			}
			msg += "\n" + l
		}
	}
	c.logf("← %d %s", code, strings.ReplaceAll(msg, "\n", " | "))
	return code, msg, nil
}

// cmd sends one command and reads its final reply. Control reads time out
// after 20 seconds so a dead server cannot hang the page forever.
func (c *Client) cmd(format string, args ...any) (int, string, error) {
	c.mu.Lock()
	if c.closed || c.conn == nil {
		c.mu.Unlock()
		return 0, "", errors.New("FTP 未连接")
	}
	conn := c.conn
	c.mu.Unlock()
	line := fmt.Sprintf(format, args...)
	if strings.ContainsAny(line, "\r\n") {
		return 0, "", errors.New("命令不能包含换行")
	}
	c.logf("→ %s", line)
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := conn.Write([]byte(line + "\r\n")); err != nil {
		return 0, "", err
	}
	code, msg, err := c.readResp()
	_ = conn.SetDeadline(time.Time{})
	return code, msg, err
}

// cmdSecret is cmd for PASS so the password stays out of the log.
func (c *Client) cmdSecret(verb, secret string) (int, string, error) {
	c.mu.Lock()
	conn := c.conn
	closed := c.closed
	c.mu.Unlock()
	if closed || conn == nil {
		return 0, "", errors.New("FTP 未连接")
	}
	c.logf("→ %s ***", verb)
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := conn.Write([]byte(verb + " " + secret + "\r\n")); err != nil {
		return 0, "", err
	}
	code, msg, err := c.readResp()
	_ = conn.SetDeadline(time.Time{})
	return code, msg, err
}

// Login authenticates with USER/PASS and switches to binary transfers.
// An empty user means "anonymous".
func (c *Client) Login(user, pass string) error {
	if strings.TrimSpace(user) == "" {
		user = "anonymous"
	}
	code, msg, err := c.cmd("USER %s", user)
	if err != nil {
		return err
	}
	if code == 331 || code == 332 {
		code, msg, err = c.cmdSecret("PASS", pass)
		if err != nil {
			return err
		}
	}
	if code != 230 && code != 202 {
		return fmt.Errorf("登录失败: %d %s", code, msg)
	}
	if _, _, err := c.cmd("TYPE I"); err != nil {
		return err
	}
	return nil
}

// openData enters passive mode (PASV, EPSV on IPv6 or when PASV is
// refused) and dials the data connection. The data host always comes from
// the control connection's peer, which works behind NAT where servers
// advertise a private address.
func (c *Client) openData() (net.Conn, error) {
	raddr, ok := c.conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return nil, errors.New("无法取得服务器地址")
	}
	host := raddr.IP.String()
	code, msg, err := c.cmd("PASV")
	if err == nil && code == 227 {
		if m := pasvRe.FindStringSubmatch(msg); m != nil {
			p1, _ := strconv.Atoi(m[5])
			p2, _ := strconv.Atoi(m[6])
			port := p1*256 + p2
			conn, derr := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 10*time.Second)
			if derr == nil {
				return conn, nil
			}
		}
	}
	code, msg, err = c.cmd("EPSV")
	if err != nil {
		return nil, err
	}
	if code != 229 {
		return nil, fmt.Errorf("PASV/EPSV 失败: %d %s", code, msg)
	}
	m := epsvRe.FindStringSubmatch(msg)
	if m == nil {
		return nil, fmt.Errorf("无法解析 EPSV 响应: %s", msg)
	}
	port, _ := strconv.Atoi(m[1])
	conn, derr := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 10*time.Second)
	if derr != nil {
		return nil, derr
	}
	return conn, nil
}

// Pwd returns the server's current directory.
func (c *Client) Pwd() (string, error) {
	code, msg, err := c.cmd("PWD")
	if err != nil {
		return "", err
	}
	if code != 257 {
		return "", fmt.Errorf("PWD 失败: %d %s", code, msg)
	}
	return unquote257(msg), nil
}

func unquote257(msg string) string {
	if i := strings.Index(msg, "\""); i >= 0 {
		rest := msg[i+1:]
		var b strings.Builder
		for j := 0; j < len(rest); j++ {
			if rest[j] == '"' {
				if j+1 < len(rest) && rest[j+1] == '"' {
					b.WriteByte('"')
					j++
					continue
				}
				return b.String()
			}
			b.WriteByte(rest[j])
		}
		return b.String()
	}
	return strings.Fields(msg)[0]
}

func (c *Client) simple(name, verb, arg string, ok ...int) error {
	line := verb
	if arg != "" {
		line += " " + arg
	}
	code, msg, err := c.cmd("%s", line)
	if err != nil {
		return err
	}
	for _, k := range ok {
		if code == k {
			return nil
		}
	}
	return fmt.Errorf("%s 失败: %d %s", name, code, msg)
}

// Cwd changes the server's working directory.
func (c *Client) Cwd(dir string) error {
	return c.simple("CWD", "CWD", dir, 250)
}

// Mkdir creates a remote directory.
func (c *Client) Mkdir(name string) error {
	return c.simple("MKD", "MKD", name, 257, 250)
}

// Remove deletes a remote file.
func (c *Client) Remove(name string) error {
	return c.simple("DELE", "DELE", name, 250)
}

// RemoveDir deletes an empty remote directory.
func (c *Client) RemoveDir(name string) error {
	return c.simple("RMD", "RMD", name, 250)
}

// Rename moves a remote file or directory.
func (c *Client) Rename(from, to string) error {
	if err := c.simple("RNFR", "RNFR", from, 350); err != nil {
		return err
	}
	return c.simple("RNTO", "RNTO", to, 250)
}

// Size asks the server for a remote file's size in bytes.
func (c *Client) Size(name string) (int64, error) {
	code, msg, err := c.cmd("SIZE %s", name)
	if err != nil {
		return 0, err
	}
	if code != 213 {
		return 0, fmt.Errorf("SIZE 失败: %d %s", code, msg)
	}
	n, perr := strconv.ParseInt(strings.TrimSpace(msg), 10, 64)
	if perr != nil {
		return 0, fmt.Errorf("无法解析 SIZE 响应: %s", msg)
	}
	return n, nil
}

// List fetches a directory listing via LIST. An empty path lists the
// current directory.
func (c *Client) List(path string) ([]Entry, error) {
	dc, err := c.openData()
	if err != nil {
		return nil, err
	}
	arg := "LIST"
	if strings.TrimSpace(path) != "" {
		arg += " " + path
	}
	code, msg, err := c.cmd("%s", arg)
	if err != nil || (code != 150 && code != 125) {
		dc.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("LIST 失败: %d %s", code, msg)
	}
	data, rerr := io.ReadAll(io.LimitReader(dc, 8<<20))
	dc.Close()
	code, msg, ferr := c.readResp()
	if ferr != nil {
		return nil, ferr
	}
	if rerr != nil {
		return nil, rerr
	}
	if code != 226 && code != 250 {
		return nil, fmt.Errorf("LIST 未完成: %d %s", code, msg)
	}
	return ParseListing(string(data)), nil
}

// Retrieve downloads name into w and returns the byte count.
func (c *Client) Retrieve(name string, w io.Writer) (int64, error) {
	return c.RetrieveResume(name, w, 0, -1)
}

// RetrieveResume downloads name into w starting at offset (0 downloads the
// whole file). A non-zero offset sends REST first and continues from that
// byte, so w should receive the remainder only (append to the existing
// prefix). total is the full file size used for progress; pass -1 to let
// the client ask the server with SIZE when a progress callback is set. The
// returned count is the number of bytes transferred by this call.
func (c *Client) RetrieveResume(name string, w io.Writer, offset, total int64) (int64, error) {
	if !validName(name) {
		return 0, errors.New("远程文件名为空或包含换行")
	}
	if offset < 0 {
		return 0, errors.New("续传偏移不能为负数")
	}
	cb := c.progressFn()
	if total < 0 && cb != nil {
		if sz, serr := c.Size(name); serr == nil {
			total = sz
		}
	}
	if offset > 0 {
		code, msg, err := c.cmd("REST %d", offset)
		if err != nil {
			return 0, err
		}
		if code != 350 {
			return 0, fmt.Errorf("服务器不支持续传: %d %s", code, msg)
		}
	}
	dc, err := c.openData()
	if err != nil {
		return 0, err
	}
	code, msg, err := c.cmd("RETR %s", name)
	if err != nil || (code != 150 && code != 125) {
		dc.Close()
		if err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("RETR 失败: %d %s", code, msg)
	}
	meter := newProgressMeter(cb, offset, total)
	n, cerr := io.Copy(&progressWriter{w: w, m: meter}, dc)
	meter.finish()
	dc.Close()
	code, msg, ferr := c.readResp()
	if cerr != nil {
		return n, cerr
	}
	if ferr != nil {
		return n, ferr
	}
	if code != 226 && code != 250 {
		return n, fmt.Errorf("下载未完成: %d %s", code, msg)
	}
	return n, nil
}

// Store uploads from r to name and returns the byte count.
func (c *Client) Store(name string, r io.Reader) (int64, error) {
	if !validName(name) {
		return 0, errors.New("远程文件名为空或包含换行")
	}
	cb := c.progressFn()
	total := int64(-1)
	if cb != nil {
		total = readerSize(r)
	}
	dc, err := c.openData()
	if err != nil {
		return 0, err
	}
	code, msg, err := c.cmd("STOR %s", name)
	if err != nil || (code != 150 && code != 125) {
		dc.Close()
		if err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("STOR 失败: %d %s", code, msg)
	}
	meter := newProgressMeter(cb, 0, total)
	n, cerr := io.Copy(dc, &progressReader{r: r, m: meter})
	meter.finish()
	dc.Close()
	code, msg, ferr := c.readResp()
	if cerr != nil {
		return n, cerr
	}
	if ferr != nil {
		return n, ferr
	}
	if code != 226 && code != 250 {
		return n, fmt.Errorf("上传未完成: %d %s", code, msg)
	}
	return n, nil
}

func validName(name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && !strings.ContainsAny(name, "\r\n")
}
