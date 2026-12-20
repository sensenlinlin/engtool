package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/proto/ftpx"
)

// ---------------------------------------------------------------------------
// shared directory rendering helpers

func sizeCell(e ftpx.Entry) string {
	if e.Dir {
		return "—"
	}
	return fmtSize(e.Size)
}

func fmtSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
	}
}

func mtimeCell(e ftpx.Entry) string {
	if e.Modified.IsZero() {
		return "—"
	}
	return e.Modified.Format("2006-01-02 15:04")
}

func kindCell(e ftpx.Entry) string {
	if e.Dir {
		return "目录"
	}
	return "文件"
}

// dirHeader is the table caption for a directory listing.
func dirHeader(c *ui.Context) {
	tableHead(c, func() {
		th(c, "名称").Grow(1)
		th(c, "大小").Width(86)
		th(c, "修改时间").Width(150)
		th(c, "类型").Width(56)
	})
}

// newDirRow renders one entry: folder icon for directories, file icon
// otherwise, with size, modification time and kind columns.
func newDirRow(c *ui.Context, e ftpx.Entry) ui.Element {
	row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(4, 8).Radius(6)
	row.Children(func() {
		if e.Dir {
			ui.Icon(c, iconFolder).Size(15, 15).TextColor(colAccent)
		} else {
			ui.Icon(c, iconFile).Size(15, 15).TextColor(colMuted)
		}
		ui.Text(c, e.Name).FontSize(12.5).FontWeight(500).TextColor(colInk).Grow(1).SingleLine()
		ui.Text(c, sizeCell(e)).Font("monospace").FontSize(12).TextColor(colMuted).Width(86).TextAlign(ui.End)
		ui.Text(c, mtimeCell(e)).Font("monospace").FontSize(12).TextColor(colMuted).Width(150).SingleLine()
		ui.Text(c, kindCell(e)).FontSize(12).TextColor(colMuted).Width(56)
	})
	return row
}

// ---------------------------------------------------------------------------
// FTP client page

type ftpClientPage struct {
	app *App

	// form (main thread)
	host, port string
	user, pass string
	dirInput   string
	newDir     string
	localPath  string
	savePath   string

	// shared with worker goroutines
	mu        sync.Mutex
	client    *ftpx.Client
	connected bool
	busy      bool
	cwd       string
	entries   []ftpx.Entry
	logs      []string
	msg       string
	lastErr   string
	// transfer progress of the running upload/download (progTotal 0 = unknown)
	progOn    bool
	progDone  int64
	progTotal int64

	// view state (main thread)
	selRow   int
	dirState ui.ListState
	logState ui.ListState
}

func newFTPClientPage(a *App) *ftpClientPage {
	p := &ftpClientPage{
		app:    a,
		host:   "127.0.0.1",
		port:   "21",
		user:   "anonymous",
		cwd:    "/",
		selRow: -1,
	}
	p.dirState.Selected = &p.selRow
	p.logState.FollowEnd = true
	return p
}

// logLine appends a timestamped line to the client log; safe from any goroutine.
func (p *ftpClientPage) logLine(text string) {
	p.mu.Lock()
	pushLog(&p.logs, text, 600)
	p.mu.Unlock()
	p.app.touch()
}

func (p *ftpClientPage) setErr(a *App, msg string) {
	p.mu.Lock()
	p.lastErr = msg
	p.msg = ""
	p.mu.Unlock()
	a.touch()
}

// run executes one client operation in the background, serialising them
// through busy so the single control connection is never interleaved.
func (p *ftpClientPage) run(a *App, what string, fn func(c *ftpx.Client) (string, error)) {
	p.mu.Lock()
	c := p.client
	if c == nil {
		p.mu.Unlock()
		p.setErr(a, "请先连接 FTP 服务器")
		return
	}
	if p.busy {
		p.mu.Unlock()
		return
	}
	p.busy = true
	p.msg = what + " …"
	p.lastErr = ""
	p.progOn = false
	p.progDone = 0
	p.progTotal = 0
	p.mu.Unlock()
	a.touch()
	go func() {
		msg, err := fn(c)
		p.mu.Lock()
		p.busy = false
		p.progOn = false
		if err != nil {
			p.lastErr = what + "失败: " + err.Error()
			p.msg = ""
		} else {
			p.msg = msg
			p.lastErr = ""
		}
		p.mu.Unlock()
		p.app.touch()
	}()
}

// beginProgress turns the transfer progress row on; total <= 0 means unknown.
func (p *ftpClientPage) beginProgress(total int64) {
	p.mu.Lock()
	p.progOn = true
	p.progDone = 0
	p.progTotal = total
	p.mu.Unlock()
}

// setProgress is the ftpx.Progress callback; safe from worker goroutines.
func (p *ftpClientPage) setProgress(done, total int64) {
	p.mu.Lock()
	p.progDone = done
	p.progTotal = total
	p.mu.Unlock()
	p.app.touch()
}

// progressFraction maps transferred/total bytes to 0..1; negative means the
// total is unknown (indeterminate activity).
func progressFraction(done, total int64) float64 {
	if total <= 0 {
		return -1
	}
	if done <= 0 {
		return 0
	}
	if done >= total {
		return 1
	}
	return float64(done) / float64(total)
}

// progressLabel formats transfer progress as "100.0 KB / 256.0 KB · 39%";
// when the total is unknown it degrades to "已传 4.0 KB".
func progressLabel(done, total int64) string {
	if total <= 0 {
		return "已传 " + fmtSize(done)
	}
	return fmt.Sprintf("%s / %s · %d%%", fmtSize(done), fmtSize(total), int(progressFraction(done, total)*100))
}

func (p *ftpClientPage) setEntries(cwd string, entries []ftpx.Entry) {
	p.mu.Lock()
	if cwd != "" {
		p.cwd = cwd
	}
	p.entries = entries
	p.mu.Unlock()
}

func (p *ftpClientPage) toggleConnect(a *App) {
	p.mu.Lock()
	cl := p.client
	p.mu.Unlock()
	if cl != nil {
		go func() {
			_ = cl.Close()
			p.mu.Lock()
			p.client = nil
			p.connected = false
			p.busy = false
			p.entries = nil
			p.msg = ""
			p.lastErr = ""
			p.mu.Unlock()
			p.logLine("SYS 已断开")
			a.runOnMain(func() { p.selRow = -1; p.dirInput = "/"; a.touch() })
			a.touch()
		}()
		return
	}
	host, port := strings.TrimSpace(p.host), strings.TrimSpace(p.port)
	if host == "" {
		p.setErr(a, "请填写主机")
		return
	}
	if _, e := net.LookupPort("tcp", port); e != nil {
		p.setErr(a, "端口须为 1~65535 的数字")
		return
	}
	addr := net.JoinHostPort(host, port)
	user, pass := p.user, p.pass
	p.mu.Lock()
	p.busy = true
	p.msg = "正在连接 " + addr + " …"
	p.lastErr = ""
	p.mu.Unlock()
	a.touch()
	go func() {
		c, err := ftpx.Dial(addr, ftpx.Options{Timeout: 5 * time.Second, Log: p.logLine})
		if err != nil {
			p.mu.Lock()
			p.busy = false
			p.lastErr = "连接失败: " + err.Error()
			p.msg = ""
			p.mu.Unlock()
			a.touch()
			return
		}
		if err := c.Login(user, pass); err != nil {
			_ = c.Close()
			p.mu.Lock()
			p.busy = false
			p.lastErr = "登录失败: " + err.Error()
			p.msg = ""
			p.mu.Unlock()
			a.touch()
			return
		}
		pwd, _ := c.Pwd()
		if pwd == "" {
			pwd = "/"
		}
		entries, lerr := c.List("")
		p.mu.Lock()
		p.client = c
		p.connected = true
		p.busy = false
		p.cwd = pwd
		p.entries = entries
		p.lastErr = ""
		p.msg = ""
		p.mu.Unlock()
		if lerr != nil {
			p.logLine("ERR LIST 失败: " + lerr.Error())
		}
		a.runOnMain(func() { p.dirInput = pwd; p.selRow = -1; a.touch() })
		a.touch()
	}()
}

func (p *ftpClientPage) goDir(a *App, dir, what string) {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	p.run(a, what, func(c *ftpx.Client) (string, error) {
		if err := c.Cwd(dir); err != nil {
			return "", err
		}
		pwd, _ := c.Pwd()
		if pwd == "" {
			pwd = "/"
		}
		entries, err := c.List("")
		if err != nil {
			return "", err
		}
		p.setEntries(pwd, entries)
		a.runOnMain(func() { p.dirInput = pwd; p.selRow = -1; a.touch() })
		return fmt.Sprintf("当前目录 %s（%d 项）", pwd, len(entries)), nil
	})
}

func (p *ftpClientPage) refreshList(c *ftpx.Client) ([]ftpx.Entry, error) {
	entries, err := c.List("")
	if err == nil {
		p.setEntries("", entries)
	}
	return entries, err
}

func (p *ftpClientPage) mkdir(a *App) {
	name := strings.TrimSpace(p.newDir)
	if name == "" {
		p.setErr(a, "请先填写要新建的目录名")
		return
	}
	p.run(a, "新建目录", func(c *ftpx.Client) (string, error) {
		if err := c.Mkdir(name); err != nil {
			return "", err
		}
		entries, err := p.refreshList(c)
		if err != nil {
			return "", err
		}
		a.runOnMain(func() { p.newDir = ""; a.touch() })
		return fmt.Sprintf("已新建目录 %s（当前 %d 项）", name, len(entries)), nil
	})
}

func (p *ftpClientPage) removeSelected(a *App) {
	p.mu.Lock()
	entries := append([]ftpx.Entry(nil), p.entries...)
	p.mu.Unlock()
	if p.selRow < 0 || p.selRow >= len(entries) {
		p.setErr(a, "请先在列表中选中要删除的文件或目录")
		return
	}
	e := entries[p.selRow]
	p.run(a, "删除", func(c *ftpx.Client) (string, error) {
		var err error
		if e.Dir {
			err = c.RemoveDir(e.Name)
		} else {
			err = c.Remove(e.Name)
		}
		if err != nil {
			return "", err
		}
		if _, err := p.refreshList(c); err != nil {
			return "", err
		}
		a.runOnMain(func() { p.selRow = -1; a.touch() })
		return "已删除 " + e.Name, nil
	})
}

func (p *ftpClientPage) upload(a *App) {
	local := strings.TrimSpace(p.localPath)
	if local == "" {
		p.setErr(a, "请先选择要上传的本地文件")
		return
	}
	remote := filepath.Base(local)
	p.run(a, "上传 "+remote, func(c *ftpx.Client) (string, error) {
		f, err := os.Open(local)
		if err != nil {
			return "", err
		}
		defer f.Close()
		total := int64(-1)
		if fi, serr := f.Stat(); serr == nil {
			total = fi.Size()
		}
		p.beginProgress(total)
		c.SetProgress(p.setProgress)
		defer c.SetProgress(nil)
		n, err := c.Store(remote, f)
		if err != nil {
			return "", err
		}
		if _, err := p.refreshList(c); err != nil {
			return "", err
		}
		return fmt.Sprintf("已上传 %s（%d 字节）→ %s", fmtSize(n), n, remote), nil
	})
}

// transferInto downloads one remote file into save. When save already holds
// a shorter prefix of the remote file the transfer resumes from its current
// size with REST; otherwise (or when the server refuses resume) the file is
// downloaded from the beginning. written counts bytes moved by this call;
// resumedFrom is the byte offset the resume started at (0 = full download).
func (p *ftpClientPage) transferInto(c *ftpx.Client, name, save string, total, have int64) (written, resumedFrom int64, err error) {
	if have > 0 && total > 0 && have < total {
		f, oerr := os.OpenFile(save, os.O_WRONLY|os.O_APPEND, 0o644)
		if oerr == nil {
			n, rerr := c.RetrieveResume(name, f, have, total)
			cerr := f.Close()
			if rerr == nil && cerr == nil {
				return n, have, nil
			}
			if rerr == nil {
				rerr = cerr
			}
			if n > 0 {
				// Keep the grown partial file so the next attempt resumes further.
				return n, have, rerr
			}
			p.logLine("SYS 服务器未接受续传，改为完整下载")
		} else {
			p.logLine("SYS 无法打开已有文件续传，改为完整下载: " + oerr.Error())
		}
	}
	f, oerr := os.Create(save)
	if oerr != nil {
		return 0, 0, oerr
	}
	n, rerr := c.RetrieveResume(name, f, 0, total)
	cerr := f.Close()
	if rerr != nil {
		_ = os.Remove(save)
		return n, 0, rerr
	}
	if cerr != nil {
		return n, 0, cerr
	}
	return n, 0, nil
}

func (p *ftpClientPage) downloadEntry(a *App, e ftpx.Entry) {
	if e.Dir {
		p.goDir(a, e.Name, "进入目录")
		return
	}
	save := strings.TrimSpace(p.savePath)
	if save == "" {
		save = filepath.Join(recordDir(), e.Name)
	}
	p.run(a, "下载 "+e.Name, func(c *ftpx.Client) (string, error) {
		if dir := filepath.Dir(save); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
		}
		total, serr := c.Size(e.Name)
		if serr != nil {
			total = e.Size
		}
		var have int64
		if fi, ferr := os.Stat(save); ferr == nil && !fi.IsDir() {
			have = fi.Size()
		}
		if have > 0 && total > 0 && have < total {
			p.logLine(fmt.Sprintf("SYS 发现本地已有 %d 字节，从偏移 %d 续传 %s（共 %d 字节）", have, have, e.Name, total))
		}
		p.beginProgress(total)
		c.SetProgress(p.setProgress)
		defer c.SetProgress(nil)
		written, resumedFrom, err := p.transferInto(c, e.Name, save, total, have)
		if err != nil {
			return "", err
		}
		a.runOnMain(func() { p.savePath = save; a.touch() })
		if resumedFrom > 0 {
			return fmt.Sprintf("已下载 %s（共 %d 字节，续传 %d 字节，自偏移 %d）→ %s ← %s",
				fmtSize(resumedFrom+written), resumedFrom+written, written, resumedFrom, e.Name, save), nil
		}
		return fmt.Sprintf("已下载 %s（%d 字节）→ %s ← %s", fmtSize(written), written, e.Name, save), nil
	})
}

func (p *ftpClientPage) downloadSelected(a *App) {
	p.mu.Lock()
	entries := append([]ftpx.Entry(nil), p.entries...)
	p.mu.Unlock()
	if p.selRow < 0 || p.selRow >= len(entries) {
		p.setErr(a, "请先在列表中选中要下载的文件")
		return
	}
	p.downloadEntry(a, entries[p.selRow])
}

func (p *ftpClientPage) pickLocal(a *App) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "选择要上传的文件"})
		if err != nil || len(paths) == 0 {
			return
		}
		a.runOnMain(func() { p.localPath = paths[0]; a.touch() })
	}()
}

func (p *ftpClientPage) pickSave(a *App) {
	defaultPath := ""
	p.mu.Lock()
	if p.selRow >= 0 && p.selRow < len(p.entries) && !p.entries[p.selRow].Dir {
		defaultPath = p.entries[p.selRow].Name
	}
	p.mu.Unlock()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: "文件下载保存为", DefaultPath: defaultPath})
		if err != nil || path == "" {
			return
		}
		a.runOnMain(func() { p.savePath = path; a.touch() })
	}()
}

func (p *ftpClientPage) view(c *ui.Context, a *App) {
	pageTitle(c, "FTP 客户端", "连接 FTP 服务器：浏览目录、上传下载文件（被动模式 PASV/EPSV）")

	p.mu.Lock()
	connected, busy := p.connected, p.busy
	cwd, msg, lastErr := p.cwd, p.msg, p.lastErr
	progOn, progDone, progTotal := p.progOn, p.progDone, p.progTotal
	entries := append([]ftpx.Entry(nil), p.entries...)
	logs := append([]string(nil), p.logs...)
	p.mu.Unlock()
	if p.selRow >= len(entries) {
		p.selRow = -1
	}
	addr := net.JoinHostPort(strings.TrimSpace(p.host), strings.TrimSpace(p.port))

	card(c, func() {
		cardHead(c, iconFolder, "连接设置")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "主机", func() { ui.TextInput(c, &p.host).Placeholder("127.0.0.1").Width(170) })
			labeled(c, "端口", func() { ui.TextInput(c, &p.port).Width(70) })
			labeled(c, "用户名", func() { ui.TextInput(c, &p.user).Placeholder("anonymous").Width(120) })
			labeled(c, "密码（可选）", func() { ui.TextInput(c, &p.pass).Width(120) })
			action(c, func() {
				if connected {
					if btn(c, iconStop, "断开").Clicked() {
						p.toggleConnect(a)
					}
				} else if primaryBtn(c, iconPlug, "连接").Clicked() {
					p.toggleConnect(a)
				}
			})
			action(c, func() {
				if connected {
					pill(c, stOk, "已连接 · "+addr)
				} else {
					pill(c, stIdle, "未连接")
				}
			})
			if busy {
				action(c, func() { pill(c, stInfo, "处理中…") })
			}
		})
		note(c, iconInfo, "被动模式（PASV / EPSV）二进制传输；用户名留空按 anonymous 登录，兼容 FileZilla / vsftpd / IIS 等标准服务器。")
		if msg != "" || lastErr != "" {
			ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
				if msg != "" {
					ui.Text(c, msg).FontSize(12).TextColor(colMuted)
				}
				if lastErr != "" {
					ui.Text(c, lastErr).FontSize(12).TextColor(colRedDeep)
				}
			})
		}
	})

	card(c, func() {
		cardHead(c, iconSend, "上传与下载")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "本地文件（上传源）", func() { ui.TextInput(c, &p.localPath).Placeholder("C:\\data\\log.txt").Width(340) })
			action(c, func() {
				if btn(c, iconFolder, "选择…").Clicked() {
					p.pickLocal(a)
				}
			})
			action(c, func() {
				if primaryBtn(c, iconUpload, "上传到当前目录").Clicked() {
					p.upload(a)
				}
			})
		})
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "保存到（下载目标）", func() { ui.TextInput(c, &p.savePath).Placeholder("留空 = 存到记录目录").Width(340) })
			action(c, func() {
				if btn(c, iconDownload, "另存为…").Clicked() {
					p.pickSave(a)
				}
			})
			action(c, func() {
				if btn(c, iconDownload, "下载选中文件").Clicked() {
					p.downloadSelected(a)
				}
			})
			ui.Spacer(c)
			hint(c, "选中行后下载；双击目录进入")
		})
		if progOn {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, "传输进度").FontSize(12).TextColor(colMuted)
				ui.Progress(c, progressFraction(progDone, progTotal)).Grow(1).TextColor(colAccent)
				ui.Text(c, progressLabel(progDone, progTotal)).Font("monospace").FontSize(12).TextColor(colInk).SingleLine()
			})
		} else {
			note(c, iconInfo, "下载时若本地目标文件已存在且小于远端文件，会自动从已有字节处断点续传；上传始终整文件覆盖（暂不支持上传续传）。")
		}
	})

	panelGrow(c, 2, iconFolder, "目录列表", func() {
		title := cwd
		if title == "" {
			title = "/"
		}
		chip(c, fmt.Sprintf("%s · %d 项", title, len(entries)))
	}, func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.dirInput).Placeholder("/").Width(240)
			action(c, func() {
				if btn(c, iconArrowRight, "进入").Clicked() {
					p.goDir(a, strings.TrimSpace(p.dirInput), "进入目录")
				}
			})
			action(c, func() {
				if btn(c, iconArrowUp, "上一级").Clicked() {
					p.goDir(a, "..", "返回上级")
				}
			})
			action(c, func() {
				if btn(c, iconRefresh, "刷新").Clicked() {
					p.goDir(a, ".", "刷新目录")
				}
			})
			ui.TextInput(c, &p.newDir).Placeholder("新目录名").Width(120)
			action(c, func() {
				if btn(c, iconPlus, "新建").Clicked() {
					p.mkdir(a)
				}
			})
			action(c, func() {
				if btn(c, iconTrash, "删除").Clicked() {
					p.removeSelected(a)
				}
			})
		})
		dirHeader(c)
		if len(entries) == 0 {
			emptyState(c, iconFolder, "目录为空或尚未连接", "连接 FTP 服务器后点“刷新”，目录与文件会显示在这里；双击目录可进入。")
			return
		}
		lst := ui.List(c, &p.dirState, len(entries), func(i int) {
			newDirRow(c, entries[i])
		}).Grow(1).FillWidth().SelectionColor(ui.RGBA(47, 107, 255, 0.16))
		if lst.Submitted() && p.selRow >= 0 && p.selRow < len(entries) {
			p.downloadEntry(a, entries[p.selRow])
		}
	})

	consolePanel(c, iconTerminal, "FTP 日志", logs, &p.logState, "尚无日志。连接、切换目录与上传下载的请求和响应会显示在这里。")
}

// ---------------------------------------------------------------------------
// FTP server page

func ftpRootDefault() string {
	return filepath.Join(filepath.Dir(recordDir()), "ftp-root")
}

type ftpserverPage struct {
	app *App

	// form (main thread)
	addr, rootDir string
	user, pass    string
	allowWrite    bool

	// shared
	mu      sync.Mutex
	srv     *ftpx.Server
	running bool
	active  int
	entries []ftpx.Entry
	logs    []string
	msg     string
	lastErr string

	// view state
	listState ui.ListState
	logState  ui.ListState
}

func newFTPServerPage(a *App) *ftpserverPage {
	p := &ftpserverPage{
		app:        a,
		addr:       "0.0.0.0:2121",
		rootDir:    ftpRootDefault(),
		user:       "anonymous",
		allowWrite: true,
	}
	p.listState.FollowEnd = false
	p.logState.FollowEnd = true
	return p
}

func (p *ftpserverPage) logLine(text string) {
	p.mu.Lock()
	pushLog(&p.logs, "SYS "+text, 400)
	p.mu.Unlock()
	p.app.touch()
}

func (p *ftpserverPage) refreshEntries() {
	dir := strings.TrimSpace(p.rootDir)
	if dir == "" {
		return
	}
	es := ftpx.LocalListing(dir)
	p.mu.Lock()
	p.entries = es
	p.active = 0
	if p.srv != nil {
		p.active = p.srv.Clients()
	}
	p.mu.Unlock()
}

func (p *ftpserverPage) toggle(a *App) {
	p.mu.Lock()
	srv := p.srv
	p.mu.Unlock()
	if srv != nil {
		p.mu.Lock()
		p.msg = "正在停止…"
		p.mu.Unlock()
		a.touch()
		go func() {
			_ = srv.Close()
			p.mu.Lock()
			p.srv = nil
			p.running = false
			p.active = 0
			p.msg = "服务已停止"
			p.mu.Unlock()
			p.app.touch()
		}()
		return
	}
	addr := strings.TrimSpace(p.addr)
	root := strings.TrimSpace(p.rootDir)
	if addr == "" {
		p.mu.Lock()
		p.lastErr = "请填写监听地址，例如 0.0.0.0:2121"
		p.mu.Unlock()
		a.touch()
		return
	}
	if root == "" {
		p.mu.Lock()
		p.lastErr = "请选择或填写根目录"
		p.mu.Unlock()
		a.touch()
		return
	}
	opt := ftpx.ServerOptions{
		Addr:     addr,
		Root:     root,
		User:     strings.TrimSpace(p.user),
		Pass:     p.pass,
		ReadOnly: !p.allowWrite,
		OnLog:    p.logLine,
	}
	p.mu.Lock()
	p.msg = "正在启动…"
	p.lastErr = ""
	p.mu.Unlock()
	a.touch()
	go func() {
		s, err := ftpx.StartServer(opt)
		if err != nil {
			p.mu.Lock()
			p.lastErr = "启动失败: " + err.Error()
			p.msg = ""
			p.mu.Unlock()
			p.app.touch()
			return
		}
		p.mu.Lock()
		p.srv = s
		p.running = true
		p.msg = ""
		p.lastErr = ""
		p.entries = ftpx.LocalListing(root)
		p.mu.Unlock()
		p.logLine(fmt.Sprintf("服务已启动 %s，根目录 %s，%s", s.Addr(), root, map[bool]string{true: "允许写入", false: "只读"}[!opt.ReadOnly]))
		p.app.touch()
	}()
}

func (p *ftpserverPage) pickRoot(a *App) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "选择 FTP 根目录", Directory: true})
		if err != nil || len(paths) == 0 {
			return
		}
		a.runOnMain(func() {
			p.rootDir = paths[0]
			p.refreshEntries()
			a.touch()
		})
	}()
}

func (p *ftpserverPage) view(c *ui.Context, a *App) {
	pageTitle(c, "FTP 服务端", "内置 FTP 服务器：让设备、客户端或资源管理器上传下载共享目录（被动模式）")

	// Keep the live client count fresh while the server runs.
	p.mu.Lock()
	running := p.running
	if running && p.srv != nil {
		p.active = p.srv.Clients()
	}
	active, msg, lastErr := p.active, p.msg, p.lastErr
	entries := append([]ftpx.Entry(nil), p.entries...)
	logs := append([]string(nil), p.logs...)
	p.mu.Unlock()

	card(c, func() {
		cardHead(c, iconServer, "服务设置")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "监听地址", func() { ui.TextInput(c, &p.addr).Placeholder("0.0.0.0:2121").Width(170) })
			labeled(c, "根目录", func() { ui.TextInput(c, &p.rootDir).Width(330) })
			action(c, func() {
				if btn(c, iconFolder, "选择目录…").Clicked() {
					p.pickRoot(a)
				}
			})
			action(c, func() {
				if running {
					if btn(c, iconStop, "停止服务").Clicked() {
						p.toggle(a)
					}
				} else if primaryBtn(c, iconPlay, "启动服务").Clicked() {
					p.toggle(a)
				}
			})
			action(c, func() {
				if running {
					pill(c, stOk, fmt.Sprintf("运行中 · %s · 连接 %d", p.addr, active))
				} else {
					pill(c, stIdle, "已停止")
				}
			})
		})
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "用户名（留空或 anonymous 允许匿名）", func() { ui.TextInput(c, &p.user).Placeholder("anonymous").Width(190) })
			labeled(c, "密码（可选）", func() { ui.TextInput(c, &p.pass).Width(140) })
			action(c, func() { ui.Checkbox(c, &p.allowWrite, "允许上传 / 删除 / 新建目录") })
		})
		note(c, iconInfo, "被动模式数据端口由系统动态分配；仅建议在可信内网使用（FTP 明文传输）。所有路径限制在根目录内，不会越界访问其他目录。")
		if msg != "" || lastErr != "" {
			ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
				if msg != "" {
					ui.Text(c, msg).FontSize(12).TextColor(colMuted)
				}
				if lastErr != "" {
					ui.Text(c, lastErr).FontSize(12).TextColor(colRedDeep)
				}
			})
		}
	})

	panelGrow(c, 2, iconFolder, "根目录文件", func() {
		chip(c, fmt.Sprintf("%d 项", len(entries)))
	}, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, iconFolder).Size(14, 14).TextColor(colFaint)
			ui.Text(c, p.rootDir).Font("monospace").FontSize(11.5).TextColor(colMuted).Grow(1).SingleLine()
			action(c, func() {
				if btn(c, iconRefresh, "刷新").Clicked() {
					p.refreshEntries()
					a.touch()
				}
			})
		})
		dirHeader(c)
		if len(entries) == 0 {
			emptyState(c, iconFolder, "根目录为空", "启动服务后，把文件放到根目录，或从客户端上传，文件会显示在这里。")
			return
		}
		ui.List(c, &p.listState, len(entries), func(i int) {
			newDirRow(c, entries[i])
		}).Grow(1).FillWidth()
	})

	consolePanel(c, iconTerminal, "服务日志", logs, &p.logState, "尚未启动。填写地址与根目录后点“启动服务”，连接、登录与收发记录会显示在这里。")
}
