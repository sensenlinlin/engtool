package ftpx

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ServerOptions configures StartServer.
type ServerOptions struct {
	// Addr is the control listen address; ":2121" when empty.
	Addr string
	// Root is the directory exposed as "/". It is created when missing.
	Root string
	// User and Pass protect the server. An empty User (or "anonymous")
	// accepts any username and password; otherwise User and Pass must
	// both match.
	User string
	Pass string
	// ReadOnly refuses uploads, deletes, renames and new directories.
	ReadOnly bool
	// OnLog receives one line per connection, login, command and error.
	OnLog func(line string)
}

// Server is a passive-mode FTP server rooted at one directory.
type Server struct {
	opt  ServerOptions
	root string
	ln   net.Listener

	mu     sync.Mutex
	closed bool
	active int32
}

// StartServer binds the control port and serves each client on its own
// goroutine until Close.
func StartServer(opt ServerOptions) (*Server, error) {
	if strings.TrimSpace(opt.Addr) == "" {
		opt.Addr = ":2121"
	}
	if strings.TrimSpace(opt.Root) == "" {
		return nil, errors.New("请填写根目录")
	}
	root, err := filepath.Abs(opt.Root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("创建根目录失败: %w", err)
	}
	ln, err := net.Listen("tcp", opt.Addr)
	if err != nil {
		return nil, err
	}
	s := &Server{opt: opt, root: root, ln: ln}
	go s.serve()
	return s, nil
}

// Addr reports the bound control address.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Clients reports the number of control connections currently open.
func (s *Server) Clients() int { return int(atomic.LoadInt32(&s.active)) }

// Close stops accepting new clients. Open sessions end when their
// clients disconnect.
func (s *Server) Close() error {
	s.mu.Lock()
	closed := s.closed
	s.closed = true
	s.mu.Unlock()
	if closed {
		return nil
	}
	return s.ln.Close()
}

func (s *Server) logf(format string, args ...any) {
	if s.opt.OnLog != nil {
		s.opt.OnLog(fmt.Sprintf(format, args...))
	}
}

func (s *Server) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		atomic.AddInt32(&s.active, 1)
		go func() {
			defer atomic.AddInt32(&s.active, -1)
			sess := &ftpSession{s: s, conn: conn, r: bufio.NewReader(conn), w: bufio.NewWriter(conn), cwd: "/"}
			sess.run()
		}()
	}
}

// Resolve maps a virtual FTP path (always starting with "/") to a path
// under the root. ".." collapses inside the root, so no argument can
// leave it.
func (s *Server) resolve(virtual string) (string, error) {
	v := strings.ReplaceAll(strings.TrimSpace(virtual), "\\", "/")
	if v == "" {
		v = "/"
	}
	v = path.Clean("/" + v)
	full := filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(v, "/")))
	rel, err := filepath.Rel(s.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errors.New("路径越界")
	}
	return full, nil
}

// virtualPath joins arg onto the session cwd and returns both the clean
// virtual path and the resolved file path.
func (s *Server) virtualPath(cwd, arg string) (string, string, error) {
	arg = strings.TrimSpace(strings.ReplaceAll(arg, "\\", "/"))
	var v string
	switch {
	case arg == "":
		v = cwd
	case strings.HasPrefix(arg, "/"):
		v = path.Clean(arg)
	default:
		v = path.Clean(path.Join(cwd, arg))
	}
	if v == "" {
		v = "/"
	}
	full, err := s.resolve(v)
	if err != nil {
		return "", "", err
	}
	return v, full, nil
}

type ftpSession struct {
	s    *Server
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer

	user       string
	authed     bool
	cwd        string
	dataLn     net.Listener
	renameFrom string

	// restOffset is the one-shot restart point set by REST and consumed by
	// the next RETR (download resume); STOR clears it because upload append
	// is not supported yet.
	restOffset int64
	restSet    bool

	loggedUser string
}

func (t *ftpSession) reply(code int, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	lines := strings.Split(msg, "\n")
	for i, line := range lines {
		sep := " "
		if i < len(lines)-1 {
			sep = "-"
		}
		if _, err := fmt.Fprintf(t.w, "%03d%s%s\r\n", code, sep, line); err != nil {
			return err
		}
	}
	return t.w.Flush()
}

func (t *ftpSession) closeData() {
	if t.dataLn != nil {
		_ = t.dataLn.Close()
		t.dataLn = nil
	}
}

func (t *ftpSession) run() {
	defer func() {
		t.closeData()
		_ = t.conn.Close()
		t.s.logf("断开 %s（用户 %s）", t.conn.RemoteAddr(), t.loggedUser)
	}()
	remote := t.conn.RemoteAddr().String()
	t.s.logf("连接 %s", remote)
	if err := t.reply(220, "EngTool FTP Server ready"); err != nil {
		return
	}
	for {
		_ = t.conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		line, err := t.r.ReadString('\n')
		if err != nil {
			if len(line) == 0 {
				return
			}
		}
		line = strings.TrimRight(line, "\r\n")
		if len(line) > 4096 {
			_ = t.reply(500, "Command line too long")
			continue
		}
		cmd, arg := splitCommand(line)
		if cmd == "" {
			continue
		}
		shown := line
		if cmd == "PASS" {
			shown = "PASS ***"
		}
		if cmd != "PASS" {
			t.s.logf("%s → %s", remote, shown)
		}
		if quit := t.dispatch(cmd, arg); quit {
			return
		}
	}
}

func splitCommand(line string) (string, string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", ""
	}
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		return strings.ToUpper(line[:i]), strings.TrimSpace(line[i+1:])
	}
	return strings.ToUpper(line), ""
}

// dispatch runs one command and reports whether the session should end.
func (t *ftpSession) dispatch(cmd, arg string) bool {
	authFree := cmd == "USER" || cmd == "PASS" || cmd == "QUIT" || cmd == "NOOP" || cmd == "SYST" || cmd == "FEAT" || cmd == "OPTS" || cmd == "AUTH"
	if !t.authed && !authFree {
		_ = t.reply(530, "Please login with USER and PASS")
		return false
	}
	switch cmd {
	case "USER":
		t.user = arg
		if t.allowsAnonymous() || strings.EqualFold(arg, t.s.opt.User) {
			_ = t.reply(331, "Password required for %s", arg)
		} else {
			_ = t.reply(331, "Password required")
		}
		t.authed = false
		return false
	case "PASS":
		if t.user == "" {
			_ = t.reply(503, "Login with USER first")
			return false
		}
		ok := false
		if t.allowsAnonymous() {
			ok = true
		} else if strings.EqualFold(t.user, t.s.opt.User) && arg == t.s.opt.Pass {
			ok = true
		}
		if !ok {
			_ = t.reply(530, "Login incorrect")
			return false
		}
		t.authed = true
		t.loggedUser = t.user
		t.s.logf("登录成功 %s（用户 %s）", t.conn.RemoteAddr(), t.user)
		_ = t.reply(230, "User logged in, proceed")
		return false
	case "QUIT":
		_ = t.reply(221, "Goodbye")
		return true
	case "NOOP":
		_ = t.reply(200, "OK")
	case "SYST":
		_ = t.reply(215, "UNIX Type: L8")
	case "FEAT":
		_ = t.reply(211, "Features:\nUTF8\nEPSV\nPASV\nSIZE\nMDTM\nREST STREAM\nMLST type*;size*;modify*;")
	case "OPTS":
		_ = t.reply(200, "OK")
	case "AUTH":
		_ = t.reply(502, "TLS not supported")
	case "TYPE":
		m := strings.ToUpper(arg)
		if m == "" {
			m = "I"
		}
		_ = t.reply(200, "Type set to %s", m)
	case "MODE":
		_ = t.reply(200, "Mode set to S")
	case "STRU":
		_ = t.reply(200, "Structure set to F")
	case "ALLO":
		_ = t.reply(202, "No storage allocation necessary")
	case "REST":
		off, ok := parseRestOffset(arg)
		if !ok {
			t.restOffset, t.restSet = 0, false
			_ = t.reply(501, "Syntax error in REST parameter: %q", arg)
			return false
		}
		t.restOffset, t.restSet = off, true
		_ = t.reply(350, "Restarting at %d. Send STORE or RETRIEVE to initiate transfer", off)
	case "PORT", "EPRT":
		_ = t.reply(502, "Active mode not supported; use PASV or EPSV")
	case "PWD", "XPWD":
		_ = t.reply(257, "\"%s\" is current directory", strings.ReplaceAll(t.cwd, "\"", "\"\""))
	case "CWD", "XCWD":
		v, full, err := t.s.virtualPath(t.cwd, arg)
		if err != nil {
			_ = t.reply(550, "Failed to change directory: %v", err)
			return false
		}
		if fi, serr := os.Stat(full); serr != nil || !fi.IsDir() {
			_ = t.reply(550, "Failed to change directory: %s", v)
			return false
		}
		t.cwd = v
		_ = t.reply(250, "Directory successfully changed to %s", v)
	case "CDUP", "XCUP":
		t.cwd = path.Dir(t.cwd)
		if t.cwd == "" || t.cwd == "." {
			t.cwd = "/"
		}
		_ = t.reply(250, "Directory successfully changed to %s", t.cwd)
	case "PASV":
		t.enterPassive(false)
	case "EPSV":
		t.enterPassive(true)
	case "SIZE":
		_, full, err := t.s.virtualPath(t.cwd, arg)
		if err != nil {
			_ = t.reply(550, "SIZE failed: %v", err)
			return false
		}
		fi, serr := os.Stat(full)
		if serr != nil || fi.IsDir() {
			_ = t.reply(550, "SIZE failed: not a regular file")
			return false
		}
		_ = t.reply(213, "%d", fi.Size())
	case "MDTM":
		_, full, err := t.s.virtualPath(t.cwd, arg)
		if err != nil {
			_ = t.reply(550, "MDTM failed: %v", err)
			return false
		}
		fi, serr := os.Stat(full)
		if serr != nil {
			_ = t.reply(550, "MDTM failed: no such file")
			return false
		}
		_ = t.reply(213, "%s", fi.ModTime().UTC().Format("20060102150405"))
	case "LIST", "NLST":
		t.handleList(cmd, arg)
	case "RETR":
		t.handleRetr(arg)
	case "STOR":
		t.handleStor(arg)
	case "DELE":
		t.mutate(arg, "DELE", func(full string) error {
			fi, err := os.Stat(full)
			if err != nil {
				return err
			}
			if fi.IsDir() {
				return errors.New("是目录")
			}
			return os.Remove(full)
		})
	case "MKD", "XMKD":
		v, full, err := t.s.virtualPath(t.cwd, arg)
		if err != nil {
			_ = t.reply(550, "MKD failed: %v", err)
			return false
		}
		if t.s.opt.ReadOnly {
			_ = t.reply(550, "Permission denied (read-only)")
			return false
		}
		if strings.TrimSpace(arg) == "" {
			_ = t.reply(550, "MKD failed: empty name")
			return false
		}
		if err := os.Mkdir(full, 0o755); err != nil {
			_ = t.reply(550, "MKD failed: %v", err)
			return false
		}
		_ = t.reply(257, "\"%s\" created", v)
	case "RMD", "XRMD":
		t.mutate(arg, "RMD", os.Remove)
	case "RNFR":
		_, full, err := t.s.virtualPath(t.cwd, arg)
		if err != nil {
			_ = t.reply(550, "RNFR failed: %v", err)
			return false
		}
		if _, serr := os.Stat(full); serr != nil {
			_ = t.reply(550, "RNFR failed: no such file")
			return false
		}
		t.renameFrom = arg
		_ = t.reply(350, "Ready for RNTO")
	case "RNTO":
		if t.s.opt.ReadOnly {
			_ = t.reply(550, "Permission denied (read-only)")
			return false
		}
		if t.renameFrom == "" {
			_ = t.reply(503, "RNFR required first")
			return false
		}
		_, fromFull, ferr := t.s.virtualPath(t.cwd, t.renameFrom)
		_, toFull, terr := t.s.virtualPath(t.cwd, arg)
		t.renameFrom = ""
		if ferr != nil || terr != nil {
			_ = t.reply(550, "RNTO failed: invalid path")
			return false
		}
		if err := os.Rename(fromFull, toFull); err != nil {
			_ = t.reply(550, "RNTO failed: %v", err)
			return false
		}
		_ = t.reply(250, "Rename successful")
	default:
		_ = t.reply(502, "Command not implemented: %s", cmd)
	}
	return false
}

func (t *ftpSession) allowsAnonymous() bool {
	u := strings.TrimSpace(t.s.opt.User)
	return u == "" || strings.EqualFold(u, "anonymous")
}

func (t *ftpSession) enterPassive(ext bool) {
	t.closeData()
	local, _ := t.conn.LocalAddr().(*net.TCPAddr)
	ip := "0.0.0.0"
	if local != nil && local.IP != nil {
		ip = local.IP.String()
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "0"))
	if err != nil {
		ln, err = net.Listen("tcp", "0.0.0.0:0")
	}
	if err != nil {
		_ = t.reply(425, "Can't open passive connection: %v", err)
		return
	}
	t.dataLn = ln
	port := ln.Addr().(*net.TCPAddr).Port
	if ext {
		_ = t.reply(229, "Entering Extended Passive Mode (|||%d|)", port)
		return
	}
	ip4 := net.ParseIP("127.0.0.1").To4()
	if local != nil {
		if v4 := local.IP.To4(); v4 != nil {
			ip4 = v4
		}
	}
	_ = t.reply(227, "Entering Passive Mode (%d,%d,%d,%d,%d,%d)", ip4[0], ip4[1], ip4[2], ip4[3], port/256, port%256)
}

// takeData accepts the pending passive data connection (10 s timeout) and
// forgets the listener.
func (t *ftpSession) takeData() (net.Conn, error) {
	ln := t.dataLn
	t.dataLn = nil
	if ln == nil {
		return nil, errors.New("use PASV or EPSV first")
	}
	defer ln.Close()
	if tl, ok := ln.(*net.TCPListener); ok {
		_ = tl.SetDeadline(time.Now().Add(10 * time.Second))
	}
	dc, err := ln.Accept()
	if err != nil {
		return nil, errors.New("data connection not established")
	}
	return dc, nil
}

func (t *ftpSession) handleList(cmd, arg string) {
	// Ignore ls options such as "-la"; the last token is the path.
	target := ""
	for _, f := range strings.Fields(arg) {
		if strings.HasPrefix(f, "-") {
			continue
		}
		target = f
	}
	v, full, err := t.s.virtualPath(t.cwd, target)
	if err != nil {
		_ = t.reply(550, "LIST failed: %v", err)
		return
	}
	fi, serr := os.Stat(full)
	if serr != nil {
		_ = t.reply(550, "LIST failed: no such file or directory")
		return
	}
	var entries []Entry
	if fi.IsDir() {
		entries = localEntries(full)
	} else {
		entries = []Entry{entryFromInfo(fi.Name(), fi)}
	}
	var payload []byte
	if cmd == "NLST" {
		var b strings.Builder
		for _, e := range entries {
			b.WriteString(e.Name + "\r\n")
		}
		payload = []byte(b.String())
	} else {
		payload = formatListing(entries)
	}
	dc, derr := t.takeData()
	if derr != nil {
		_ = t.reply(425, "Use PASV or EPSV first")
		return
	}
	_ = t.reply(150, "Here comes the directory listing")
	if _, werr := dc.Write(payload); werr != nil {
		dc.Close()
		_ = t.reply(426, "Connection closed; transfer aborted")
		return
	}
	_ = dc.Close()
	_ = t.reply(226, "Directory send OK")
	t.s.logf("%s ← %s %s (%d 项)", t.conn.RemoteAddr(), cmd, v, len(entries))
}

// parseRestOffset accepts only a plain non-negative decimal integer.
func parseRestOffset(arg string) (int64, bool) {
	if arg == "" {
		return 0, false
	}
	for i := 0; i < len(arg); i++ {
		if arg[i] < '0' || arg[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// takeRest consumes the one-shot restart offset set by REST.
func (t *ftpSession) takeRest() (int64, bool) {
	off, set := t.restOffset, t.restSet
	t.restOffset, t.restSet = 0, false
	return off, set
}

func (t *ftpSession) handleRetr(arg string) {
	offset, _ := t.takeRest()
	if strings.TrimSpace(arg) == "" {
		_ = t.reply(550, "RETR failed: empty name")
		return
	}
	_, full, err := t.s.virtualPath(t.cwd, arg)
	if err != nil {
		_ = t.reply(550, "RETR failed: %v", err)
		return
	}
	fi, serr := os.Stat(full)
	if serr != nil || fi.IsDir() {
		_ = t.reply(550, "RETR failed: no such regular file")
		return
	}
	if offset > fi.Size() {
		t.closeData()
		_ = t.reply(554, "REST offset %d is beyond the end of %s (%d bytes)", offset, path.Base(full), fi.Size())
		return
	}
	f, oerr := os.Open(full)
	if oerr != nil {
		_ = t.reply(550, "RETR failed: %v", oerr)
		return
	}
	defer f.Close()
	if offset > 0 {
		if _, serr := f.Seek(offset, io.SeekStart); serr != nil {
			t.closeData()
			_ = t.reply(551, "REST failed: %v", serr)
			return
		}
	}
	dc, derr := t.takeData()
	if derr != nil {
		_ = t.reply(425, "Use PASV or EPSV first")
		return
	}
	_ = t.reply(150, "Opening BINARY mode data connection for %s (%d bytes)", path.Base(full), fi.Size()-offset)
	n, cerr := io.Copy(dc, f)
	_ = dc.Close()
	if cerr != nil {
		_ = t.reply(426, "Connection closed; transfer aborted")
		return
	}
	_ = t.reply(226, "Transfer complete")
	if offset > 0 {
		t.s.logf("%s → RETR %s 自 %d 字节续传（本次 %d 字节）", t.conn.RemoteAddr(), arg, offset, n)
		return
	}
	t.s.logf("%s → RETR %s (%d 字节)", t.conn.RemoteAddr(), arg, n)
}

func (t *ftpSession) handleStor(arg string) {
	// Upload resume (REST + STOR / APPE) is not implemented yet; drop any
	// pending restart offset so a stale REST cannot affect later commands.
	t.takeRest()
	if t.s.opt.ReadOnly {
		_ = t.reply(550, "Permission denied (read-only)")
		return
	}
	if strings.TrimSpace(arg) == "" {
		_ = t.reply(550, "STOR failed: empty name")
		return
	}
	v, full, err := t.s.virtualPath(t.cwd, arg)
	if err != nil {
		_ = t.reply(550, "STOR failed: %v", err)
		return
	}
	if fi, serr := os.Stat(full); serr == nil && fi.IsDir() {
		_ = t.reply(550, "STOR failed: target is a directory")
		return
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		_ = t.reply(550, "STOR failed: %v", err)
		return
	}
	dc, derr := t.takeData()
	if derr != nil {
		_ = t.reply(425, "Use PASV or EPSV first")
		return
	}
	defer dc.Close()
	f, oerr := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if oerr != nil {
		_ = t.reply(550, "STOR failed: %v", oerr)
		return
	}
	_ = t.reply(150, "Ok to send data")
	n, cerr := io.Copy(f, dc)
	ferr := f.Close()
	if cerr != nil || ferr != nil {
		_ = t.reply(426, "Connection closed; transfer aborted")
		return
	}
	_ = t.reply(226, "Transfer complete")
	t.s.logf("%s ← STOR %s (%d 字节)", t.conn.RemoteAddr(), v, n)
}

func (t *ftpSession) mutate(arg, verb string, fn func(full string) error) {
	if t.s.opt.ReadOnly {
		_ = t.reply(550, "Permission denied (read-only)")
		return
	}
	if strings.TrimSpace(arg) == "" {
		_ = t.reply(550, "%s failed: empty name", verb)
		return
	}
	_, full, err := t.s.virtualPath(t.cwd, arg)
	if err != nil {
		_ = t.reply(550, "%s failed: %v", verb, err)
		return
	}
	if err := fn(full); err != nil {
		_ = t.reply(550, "%s failed: %v", verb, err)
		return
	}
	_ = t.reply(250, "%s successful", verb)
}

// localEntries lists dir sorted with directories first, then names.
func localEntries(dir string) []Entry {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		fi, err := de.Info()
		if err != nil {
			continue
		}
		out = append(out, entryFromInfo(de.Name(), fi))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func entryFromInfo(name string, fi os.FileInfo) Entry {
	mode := ""
	if m := fi.Mode().Perm(); m != 0 {
		const rwx = "rwx"
		b := []byte("---------")
		for i := 0; i < 9; i++ {
			if m&(1<<uint(8-i)) != 0 {
				b[i] = rwx[i%3]
			}
		}
		mode = string(b)
	}
	return Entry{Name: name, Size: fi.Size(), Dir: fi.IsDir(), Modified: fi.ModTime(), Mode: mode}
}

// LocalListing returns the entries of a local directory in the same shape
// as List, for previews on the server page.
func LocalListing(dir string) []Entry {
	return localEntries(dir)
}

// ParseSize is a small helper for tests and callers formatting sizes.
func ParseSize(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}
