package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/codec"
	"atomgit.com/sensenlin91/engtool/internal/proto/modbus"
)

var modbusReadChoices = []string{"01 读线圈", "02 读离散输入", "03 读保持寄存器", "04 读输入寄存器"}

func parseUint16(s string) (uint16, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 0, 16)
	if err != nil {
		return 0, fmt.Errorf("须为 0~65535（可用 0x 十六进制）: %q", strings.TrimSpace(s))
	}
	return uint16(v), nil
}

// splitValueList splits a comma / space / semicolon separated list (ASCII
// or full-width punctuation) into trimmed, non-empty tokens.
func splitValueList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || unicode.IsSpace(r)
	})
}

// parseRegList parses up to 123 register values (decimal or 0x hex).
func parseRegList(s string) ([]uint16, error) {
	tokens := splitValueList(s)
	if len(tokens) == 0 {
		return nil, errors.New("寄存器值列表不能为空，例如 100, 200, 0x12C")
	}
	if len(tokens) > 123 {
		return nil, fmt.Errorf("写多个寄存器最多 123 个值，当前 %d 个", len(tokens))
	}
	out := make([]uint16, 0, len(tokens))
	for i, tok := range tokens {
		v, err := strconv.ParseUint(tok, 0, 16)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个寄存器值 %q 无效，须为 0~65535（可用 0x 十六进制）", i+1, tok)
		}
		out = append(out, uint16(v))
	}
	return out, nil
}

// parseCoilList parses up to 1960 coil states written as 0 or 1.
func parseCoilList(s string) ([]bool, error) {
	tokens := splitValueList(s)
	if len(tokens) == 0 {
		return nil, errors.New("线圈值列表不能为空，例如 1, 0, 1, 1")
	}
	if len(tokens) > 1960 {
		return nil, fmt.Errorf("写多个线圈最多 1960 个值，当前 %d 个", len(tokens))
	}
	out := make([]bool, 0, len(tokens))
	for i, tok := range tokens {
		switch strings.ToLower(tok) {
		case "0", "off":
			out = append(out, false)
		case "1", "on":
			out = append(out, true)
		default:
			return nil, fmt.Errorf("第 %d 个线圈值 %q 无效，须为 0 或 1", i+1, tok)
		}
	}
	return out, nil
}

// checkRange verifies that addr plus qty stays within 0~65535.
func checkRange(addr uint16, qty int) error {
	if int(addr)+qty > 65536 {
		return fmt.Errorf("地址越界：起始 %d 数量 %d 超过 65535", addr, qty)
	}
	return nil
}

func parityName(p string) string {
	switch p {
	case "奇":
		return "odd"
	case "偶":
		return "even"
	default:
		return "none"
	}
}

// ---------------------------------------------------------------------------
// Modbus master (RTU / ASCII / TCP share this page)

// Serial master constructors, kept as variables so page tests can check
// which transport connect() picks without a physical serial port.
var (
	modbusOpenRTU   = modbus.OpenRTU
	modbusOpenASCII = modbus.OpenASCII
)

type modbusMasterPage struct {
	app  *App
	mode string // "rtu" or "tcp"

	// connection form
	portName    string
	serialProto string // "RTU" or "ASCII" for the serial modes
	baud        string
	dataBits    string
	parity      string
	stopBits    string
	unit        string
	tcpAddr     string

	// read/write form
	fcChoice   string
	startAddr  string
	quantity   string
	writeAddr  string
	writeValue string
	coilOn     bool

	// multi-write form (FC 16 / FC 15)
	mwAddr string
	mwRegs string
	mwBits string

	mu           sync.Mutex
	master       *modbus.Master
	logs         []string
	results      []string
	resultsTitle string
	lastErr      string
	logState     ui.ListState
	resultState  ui.ListState
}

func newModbusMasterPage(a *App, mode string) *modbusMasterPage {
	p := &modbusMasterPage{
		app:         a,
		mode:        mode,
		portName:    "COM3",
		serialProto: "RTU",
		baud:        "9600",
		dataBits:    "8",
		parity:      "无",
		stopBits:    "1",
		unit:        "1",
		tcpAddr:     "127.0.0.1:502",
		fcChoice:    modbusReadChoices[2],
		startAddr:   "0",
		quantity:    "10",
		writeAddr:   "0",
		writeValue:  "1234",
		coilOn:      true,
		mwAddr:      "0",
		mwRegs:      "100, 200, 300",
		mwBits:      "1, 0, 1, 1",
	}
	p.logState.FollowEnd = true
	p.resultState.FollowEnd = true
	return p
}

func (p *modbusMasterPage) ascii() bool {
	return p.mode == "rtu" && p.serialProto == "ASCII"
}

func (p *modbusMasterPage) title() string {
	if p.mode == "rtu" {
		if p.ascii() {
			return "Modbus ASCII 主站"
		}
		return "Modbus RTU 主站"
	}
	return "Modbus TCP 主站"
}

func (p *modbusMasterPage) subtitle() string {
	if p.mode == "rtu" {
		if p.ascii() {
			return "串口 Modbus ASCII 主站（: 起始、LRC、CRLF）：读线圈/离散量/寄存器，写单线圈/单寄存器与多写 (16)/(15)"
		}
		return "串口 Modbus RTU 主站：读线圈/离散量/寄存器，写单线圈/单寄存器，支持多寄存器 (16) 与多线圈 (15) 批量写"
	}
	return "Modbus TCP 主站（MBAP）：读线圈/离散量/寄存器，写单线圈/单寄存器，支持多寄存器 (16) 与多线圈 (15) 批量写"
}

func (p *modbusMasterPage) current() *modbus.Master {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.master
}

func (p *modbusMasterPage) logLine(text string) {
	p.mu.Lock()
	pushLog(&p.logs, text, 400)
	p.mu.Unlock()
	p.app.touch()
}

func (p *modbusMasterPage) setErr(msg string) {
	p.mu.Lock()
	p.lastErr = msg
	p.mu.Unlock()
	p.app.touch()
}

func (p *modbusMasterPage) connect(a *App) {
	p.setErr("")
	unit, err := strconv.Atoi(strings.TrimSpace(p.unit))
	if err != nil || unit < 0 || unit > 247 {
		p.setErr("从站地址须为 0~247")
		return
	}
	var m *modbus.Master
	if p.mode == "rtu" {
		baud, e1 := strconv.Atoi(strings.TrimSpace(p.baud))
		db, _ := strconv.Atoi(p.dataBits)
		sb, _ := strconv.Atoi(p.stopBits)
		if e1 != nil {
			p.setErr("波特率无效")
			return
		}
		cfg := modbus.RTUConfig{Port: strings.TrimSpace(p.portName), Baud: baud, DataBits: db, Parity: parityName(p.parity), StopBits: sb, Unit: byte(unit), Timeout: 1500 * time.Millisecond}
		if p.ascii() {
			m, err = modbusOpenASCII(cfg)
		} else {
			m, err = modbusOpenRTU(cfg)
		}
	} else {
		m, err = modbus.OpenTCP(strings.TrimSpace(p.tcpAddr), byte(unit), 3*time.Second)
	}
	if err != nil {
		p.setErr(err.Error())
		p.logLine("ERR " + err.Error())
		return
	}
	kind := m.Kind()
	m.OnFrame = func(dir string, frame []byte) {
		text := modbusFrameText(kind, frame)
		p.mu.Lock()
		pushLog(&p.logs, fmt.Sprintf("%s  %s", dir, text), 400)
		p.mu.Unlock()
		p.app.touch()
	}
	p.mu.Lock()
	old := p.master
	p.master = m
	p.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	p.logLine("SYS 已连接 " + m.Desc() + fmt.Sprintf("（从站 %d）", unit))
}

// modbusFrameText formats a wire frame for the log console: ASCII frames
// are already printable text (without the trailing CRLF), RTU/TCP frames
// are shown as spaced hex.
func modbusFrameText(kind string, frame []byte) string {
	if kind == "ascii" {
		return strings.TrimRight(string(frame), "\r\n")
	}
	return codec.EncodeHex(frame)
}

func (p *modbusMasterPage) disconnect(a *App) {
	if m := p.current(); m != nil {
		_ = m.Close()
		p.mu.Lock()
		p.master = nil
		p.mu.Unlock()
		p.logLine("SYS 已断开")
	}
	p.setErr("")
}

func (p *modbusMasterPage) read(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	start, err := parseUint16(p.startAddr)
	if err != nil {
		p.setErr("起始地址" + err.Error())
		return
	}
	qty, err := parseUint16(p.quantity)
	if err != nil || qty == 0 {
		p.setErr("数量须为 1~2000 的整数")
		return
	}
	fc := 0
	for i, name := range modbusReadChoices {
		if name == p.fcChoice {
			fc = i
		}
	}
	go func() {
		var lines []string
		var title string
		var err error
		switch fc {
		case 0, 1:
			var bits []bool
			if fc == 0 {
				title = fmt.Sprintf("读线圈 起始 %d 数量 %d", start, qty)
				bits, err = m.ReadCoils(start, qty)
			} else {
				title = fmt.Sprintf("读离散输入 起始 %d 数量 %d", start, qty)
				bits, err = m.ReadDiscreteInputs(start, qty)
			}
			for i, b := range bits {
				state := "OFF (0)"
				if b {
					state = "ON (1)"
				}
				lines = append(lines, fmt.Sprintf("%5d (0x%04X)   %s", int(start)+i, int(start)+i, state))
			}
		case 2, 3:
			var regs []uint16
			if fc == 2 {
				title = fmt.Sprintf("读保持寄存器 起始 %d 数量 %d", start, qty)
				regs, err = m.ReadHoldingRegisters(start, qty)
			} else {
				title = fmt.Sprintf("读输入寄存器 起始 %d 数量 %d", start, qty)
				regs, err = m.ReadInputRegisters(start, qty)
			}
			for i, v := range regs {
				a := int(start) + i
				lines = append(lines, fmt.Sprintf("%5d (0x%04X) = 0x%04X  %5d  %016b", a, a, v, v, v))
			}
		}
		p.mu.Lock()
		if err != nil {
			p.lastErr = err.Error()
			pushLog(&p.logs, "ERR "+title+" 失败: "+err.Error(), 400)
		} else {
			p.lastErr = ""
			p.results = lines
			p.resultsTitle = title
			pushLog(&p.logs, fmt.Sprintf("SYS %s 成功，共 %d 项", title, len(lines)), 400)
		}
		p.mu.Unlock()
		p.app.touch()
	}()
}

func (p *modbusMasterPage) writeRegister(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	addr, err := parseUint16(p.writeAddr)
	if err != nil {
		p.setErr("写地址" + err.Error())
		return
	}
	val, err := parseUint16(p.writeValue)
	if err != nil {
		p.setErr("写入值" + err.Error())
		return
	}
	go func() {
		err := m.WriteSingleRegister(addr, val)
		p.mu.Lock()
		if err != nil {
			p.lastErr = err.Error()
			pushLog(&p.logs, fmt.Sprintf("ERR 写单寄存器 [%d]=%d 失败: %v", addr, val, err), 400)
		} else {
			p.lastErr = ""
			p.resultsTitle = fmt.Sprintf("写单个保持寄存器 [%d] = 0x%04X (%d)", addr, val, val)
			p.results = []string{fmt.Sprintf("%5d (0x%04X) = 0x%04X  %5d  写入成功", addr, addr, val, val)}
			pushLog(&p.logs, fmt.Sprintf("SYS 写单寄存器 [%d] = 0x%04X 成功", addr, val), 400)
		}
		p.mu.Unlock()
		p.app.touch()
	}()
}

func (p *modbusMasterPage) writeCoil(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	addr, err := parseUint16(p.writeAddr)
	if err != nil {
		p.setErr("写地址" + err.Error())
		return
	}
	on := p.coilOn
	go func() {
		err := m.WriteSingleCoil(addr, on)
		p.mu.Lock()
		if err != nil {
			p.lastErr = err.Error()
			pushLog(&p.logs, fmt.Sprintf("ERR 写单线圈 [%d] 失败: %v", addr, err), 400)
		} else {
			p.lastErr = ""
			state := "OFF"
			if on {
				state = "ON"
			}
			p.resultsTitle = fmt.Sprintf("写单个线圈 [%d] = %s", addr, state)
			p.results = []string{fmt.Sprintf("%5d (0x%04X)   %s  写入成功", addr, addr, state)}
			pushLog(&p.logs, fmt.Sprintf("SYS 写单线圈 [%d] = %s 成功", addr, state), 400)
		}
		p.mu.Unlock()
		p.app.touch()
	}()
}

// writeMultiRegisters validates the multi-write form and sends FC16.
func (p *modbusMasterPage) writeMultiRegisters(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	addr, err := parseUint16(p.mwAddr)
	if err != nil {
		p.setErr("批量起始地址" + err.Error())
		return
	}
	values, err := parseRegList(p.mwRegs)
	if err != nil {
		p.setErr(err.Error())
		return
	}
	if err := checkRange(addr, len(values)); err != nil {
		p.setErr(err.Error())
		return
	}
	go func() {
		err := m.WriteMultipleRegisters(addr, values)
		p.mu.Lock()
		if err != nil {
			p.lastErr = err.Error()
			pushLog(&p.logs, fmt.Sprintf("ERR 写多寄存器 起始 %d 数量 %d 失败: %v", addr, len(values), err), 400)
		} else {
			last := int(addr) + len(values) - 1
			title := fmt.Sprintf("写多个保持寄存器 (16) 起始 %d 数量 %d（%d~%d）", addr, len(values), addr, last)
			lines := make([]string, len(values))
			for i, v := range values {
				lines[i] = fmt.Sprintf("%5d (0x%04X) = 0x%04X  %5d  写入成功", int(addr)+i, int(addr)+i, v, v)
			}
			p.lastErr = ""
			p.resultsTitle = title
			p.results = lines
			pushLog(&p.logs, fmt.Sprintf("SYS 写多寄存器 起始 %d 数量 %d 成功（地址 %d~%d）", addr, len(values), addr, last), 400)
		}
		p.mu.Unlock()
		p.app.touch()
	}()
}

// writeMultiCoils validates the multi-coil form and sends FC15.
func (p *modbusMasterPage) writeMultiCoils(a *App) {
	p.setErr("")
	m := p.current()
	if m == nil {
		p.setErr("请先连接")
		return
	}
	addr, err := parseUint16(p.mwAddr)
	if err != nil {
		p.setErr("批量起始地址" + err.Error())
		return
	}
	bits, err := parseCoilList(p.mwBits)
	if err != nil {
		p.setErr(err.Error())
		return
	}
	if err := checkRange(addr, len(bits)); err != nil {
		p.setErr(err.Error())
		return
	}
	go func() {
		err := m.WriteMultipleCoils(addr, bits)
		p.mu.Lock()
		if err != nil {
			p.lastErr = err.Error()
			pushLog(&p.logs, fmt.Sprintf("ERR 写多线圈 起始 %d 数量 %d 失败: %v", addr, len(bits), err), 400)
		} else {
			last := int(addr) + len(bits) - 1
			title := fmt.Sprintf("写多个线圈 (15) 起始 %d 数量 %d（%d~%d）", addr, len(bits), addr, last)
			lines := make([]string, len(bits))
			for i, on := range bits {
				state := "OFF (0)"
				if on {
					state = "ON (1)"
				}
				lines[i] = fmt.Sprintf("%5d (0x%04X)   %s  写入成功", int(addr)+i, int(addr)+i, state)
			}
			p.lastErr = ""
			p.resultsTitle = title
			p.results = lines
			pushLog(&p.logs, fmt.Sprintf("SYS 写多线圈 起始 %d 数量 %d 成功（地址 %d~%d）", addr, len(bits), addr, last), 400)
		}
		p.mu.Unlock()
		p.app.touch()
	}()
}

func (p *modbusMasterPage) view(c *ui.Context, a *App) {
	pageTitle(c, p.title(), p.subtitle())

	m := p.current()
	p.mu.Lock()
	lastErr := p.lastErr
	p.mu.Unlock()
	connIcon := iconGlobe
	if p.mode == "rtu" {
		connIcon = iconTable
	}

	card(c, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
			ui.Icon(c, connIcon).FontSize(15).TextColor(colAccent)
			ui.Text(c, "连接设置").FontSize(13.5).FontWeight(600).TextColor(colInk)
			ui.Spacer(c)
			if m != nil {
				pill(c, stOk, "已连接 · "+m.Desc())
			} else {
				pill(c, stIdle, "未连接")
			}
		})
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			if p.mode == "rtu" {
				labeled(c, "串口", func() { ui.TextInput(c, &p.portName).Placeholder("COM3").Width(100) })
				labeled(c, "串口协议", func() { ui.Select(c, &p.serialProto, []string{"RTU", "ASCII"}).Width(84) })
				labeled(c, "波特率", func() { ui.Select(c, &p.baud, baudChoices) })
				labeled(c, "数据位", func() { ui.Select(c, &p.dataBits, []string{"8", "7", "6", "5"}) })
				labeled(c, "校验", func() { ui.Select(c, &p.parity, []string{"无", "奇", "偶"}) })
				labeled(c, "停止位", func() { ui.Select(c, &p.stopBits, []string{"1", "2"}) })
			} else {
				labeled(c, "目标地址", func() { ui.TextInput(c, &p.tcpAddr).Placeholder("127.0.0.1:502").Width(190) })
			}
			labeled(c, "从站地址", func() { ui.TextInput(c, &p.unit).Width(80) })
			action(c, func() {
				if m != nil {
					if btn(c, iconStop, "断开").Clicked() {
						p.disconnect(a)
					}
				} else if primaryBtn(c, iconPlug, "连接").Clicked() {
					p.connect(a)
				}
			})
		})
		if lastErr != "" {
			ui.Row(c).FillWidth().Children(func() {
				ui.Text(c, lastErr).FontSize(12).TextColor(colRedDeep).Grow(1)
			})
		}
	})

	card(c, func() {
		cardHead(c, iconSliders, "读写操作")
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "功能码", func() { ui.Select(c, &p.fcChoice, modbusReadChoices) })
			labeled(c, "起始地址", func() { ui.TextInput(c, &p.startAddr).Width(90) })
			labeled(c, "数量", func() { ui.TextInput(c, &p.quantity).Width(70) })
			action(c, func() {
				if primaryBtn(c, iconDownload, "读取").Clicked() {
					p.read(a)
				}
			})
		})
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "写入地址", func() { ui.TextInput(c, &p.writeAddr).Width(90) })
			labeled(c, "写入值 (0~65535 或 0x)", func() { ui.TextInput(c, &p.writeValue).Width(170) })
			action(c, func() {
				if btn(c, nil, "写单寄存器 (06)").Clicked() {
					p.writeRegister(a)
				}
			})
			action(c, func() { ui.Checkbox(c, &p.coilOn, "线圈合 (ON)") })
			action(c, func() {
				if btn(c, nil, "写单线圈 (05)").Clicked() {
					p.writeCoil(a)
				}
			})
		})
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "批量起始地址", func() { ui.TextInput(c, &p.mwAddr).Width(90) })
			labeled(c, "寄存器值 (≤123，逗号/空格分隔)", func() { ui.TextInput(c, &p.mwRegs).Width(200) })
			action(c, func() {
				if btn(c, nil, "写多寄存器 (16)").Clicked() {
					p.writeMultiRegisters(a)
				}
			})
			labeled(c, "线圈值 (0/1，≤1960)", func() { ui.TextInput(c, &p.mwBits).Width(150) })
			action(c, func() {
				if btn(c, nil, "写多线圈 (15)").Clicked() {
					p.writeMultiCoils(a)
				}
			})
		})
	})

	p.mu.Lock()
	title := p.resultsTitle
	results := append([]string(nil), p.results...)
	logs := append([]string(nil), p.logs...)
	p.mu.Unlock()

	if title == "" {
		title = "读取 / 写入结果"
	}
	ui.Column(c).Grow(1).FillWidth().Gap(12).Children(func() {
		panel(c, iconTable, title, func() { chip(c, fmt.Sprintf("%d 项", len(results))) }, func() {
			if len(results) == 0 {
				emptyState(c, iconTable, "尚无结果", "连接后选择功能码、起始地址与数量，点“读取”。")
				return
			}
			ui.List(c, &p.resultState, len(results), func(i int) {
				row := ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(3, 8).Radius(6)
				row.Children(func() {
					ui.Text(c, results[i]).Font("monospace").FontSize(12).TextColor(colInk).Selectable().Grow(1)
				})
				if row.Hovered() {
					row.Background(colField)
				}
			}).Grow(1).FillWidth()
		})
		panel(c, iconTerminal, "通讯帧日志", func() { chip(c, fmt.Sprintf("%d 条", len(logs))) }, func() {
			console(c, logs, &p.logState, "尚无通讯记录。连接并读写后，TX 请求帧与 RX 响应帧会显示在这里。")
		})
	})
}

// ---------------------------------------------------------------------------
// Modbus slave simulator (TCP / RTU / ASCII)

// modbusStartASCIISlave is a variable so page tests can check which
// constructor start() picks without a physical serial port.
var modbusStartASCIISlave = modbus.StartASCIISlave

type modbusSlavePage struct {
	app *App

	mode       int // 0 TCP, 1 RTU, 2 ASCII
	addr       string
	portName   string
	baud       string
	dataBits   string
	parity     string
	stopBits   string
	unit       string
	autoInc    bool
	area       int // 0 线圈, 1 离散输入, 2 保持寄存器, 3 输入寄存器
	writeAddr  string
	writeValue string
	lastErr    string

	bank *modbus.Bank

	mu       sync.Mutex
	tcp      *modbus.TCPSlave
	rtu      *modbus.RTUSlave
	ascii    *modbus.ASCIISlave
	bumpStop chan struct{}
	logs     []string
	logState ui.ListState
}

func newModbusSlavePage(a *App) *modbusSlavePage {
	p := &modbusSlavePage{
		app:        a,
		addr:       "0.0.0.0:502",
		portName:   "COM3",
		baud:       "9600",
		dataBits:   "8",
		parity:     "无",
		stopBits:   "1",
		unit:       "1",
		writeAddr:  "0",
		writeValue: "1234",
		bank:       modbus.NewBank(100),
	}
	p.logState.FollowEnd = true
	return p
}

func (p *modbusSlavePage) running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tcp != nil || p.rtu != nil || p.ascii != nil
}

// slaveFrameText formats a slave wire frame for the log console: ASCII
// lines are already printable text (CRLF trimmed), TCP/RTU frames are hex.
func (p *modbusSlavePage) slaveFrameText(frame []byte) string {
	if p.mode == 2 {
		return modbusFrameText("ascii", frame)
	}
	return codec.EncodeHex(frame)
}

func (p *modbusSlavePage) logLine(text string) {
	p.mu.Lock()
	pushLog(&p.logs, text, 400)
	p.mu.Unlock()
	p.app.touch()
}

func (p *modbusSlavePage) start(a *App) {
	p.lastErr = ""
	p.mu.Lock()
	if p.tcp != nil || p.rtu != nil || p.ascii != nil {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()

	unit, _ := strconv.Atoi(strings.TrimSpace(p.unit))
	if unit < 0 || unit > 247 {
		p.lastErr = "从站地址须为 0~247"
		return
	}
	onFrame := func(dir string, frame []byte) {
		p.mu.Lock()
		pushLog(&p.logs, fmt.Sprintf("%s  %s", dir, p.slaveFrameText(frame)), 400)
		p.mu.Unlock()
		p.app.touch()
	}
	onRequest := func(line string) {
		p.mu.Lock()
		pushLog(&p.logs, "SYS "+line, 400)
		p.mu.Unlock()
		p.app.touch()
	}

	if p.mode == 0 {
		addr := strings.TrimSpace(p.addr)
		if !strings.Contains(addr, ":") {
			addr = ":" + addr
		}
		slave, err := modbus.StartTCPSlave(addr, p.bank)
		if err != nil {
			p.lastErr = err.Error()
			p.logLine("ERR " + err.Error())
			return
		}
		slave.OnFrame = onFrame
		slave.OnRequest = onRequest
		p.mu.Lock()
		p.tcp = slave
		p.mu.Unlock()
		p.logLine("SYS Modbus TCP 从站已启动，监听 " + slave.Addr() + fmt.Sprintf("（从站地址 %d，任意地址请求均应答）", unit))
	} else {
		baud, err := strconv.Atoi(strings.TrimSpace(p.baud))
		if err != nil {
			p.lastErr = "波特率无效"
			return
		}
		db, _ := strconv.Atoi(p.dataBits)
		sb, _ := strconv.Atoi(p.stopBits)
		cfg := modbus.RTUConfig{Port: strings.TrimSpace(p.portName), Baud: baud, DataBits: db, Parity: parityName(p.parity), StopBits: sb, Unit: byte(unit)}
		if p.mode == 2 {
			slave, err := modbusStartASCIISlave(cfg, p.bank)
			if err != nil {
				p.lastErr = err.Error()
				p.logLine("ERR " + err.Error())
				return
			}
			slave.OnFrame = onFrame
			slave.OnRequest = onRequest
			p.mu.Lock()
			p.ascii = slave
			p.mu.Unlock()
			p.logLine("SYS Modbus ASCII 从站已启动: " + slave.Desc() + fmt.Sprintf("（从站地址 %d，0 表示应答所有地址）", unit))
		} else {
			slave, err := modbus.StartRTUSlave(cfg, p.bank)
			if err != nil {
				p.lastErr = err.Error()
				p.logLine("ERR " + err.Error())
				return
			}
			slave.OnFrame = onFrame
			slave.OnRequest = onRequest
			p.mu.Lock()
			p.rtu = slave
			p.mu.Unlock()
			p.logLine("SYS Modbus RTU 从站已启动: " + slave.Desc() + fmt.Sprintf("（从站地址 %d，0 表示应答所有地址）", unit))
		}
	}
	p.app.touch()
}

func (p *modbusSlavePage) stop(a *App) {
	p.mu.Lock()
	tcp, rtu, ascii := p.tcp, p.rtu, p.ascii
	p.tcp, p.rtu, p.ascii = nil, nil, nil
	p.mu.Unlock()
	if tcp != nil {
		if err := tcp.Close(); err != nil {
			p.logLine("ERR 关闭 TCP 从站: " + err.Error())
		}
		p.logLine("SYS Modbus TCP 从站已停止")
	}
	if rtu != nil {
		if err := rtu.Close(); err != nil {
			p.logLine("ERR 关闭 RTU 从站: " + err.Error())
		}
		p.logLine("SYS Modbus RTU 从站已停止")
	}
	if ascii != nil {
		if err := ascii.Close(); err != nil {
			p.logLine("ERR 关闭 ASCII 从站: " + err.Error())
		}
		p.logLine("SYS Modbus ASCII 从站已停止")
	}
	p.app.touch()
}

func (p *modbusSlavePage) syncBump(a *App) {
	p.mu.Lock()
	old := p.bumpStop
	p.bumpStop = nil
	p.mu.Unlock()
	if old != nil {
		close(old)
	}
	if !p.autoInc {
		return
	}
	stop := make(chan struct{})
	p.mu.Lock()
	p.bumpStop = stop
	p.mu.Unlock()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				p.bank.BumpInputs(1)
				a.touch()
			}
		}
	}()
}

func (p *modbusSlavePage) writeHolding(a *App) {
	addr, err := parseUint16(p.writeAddr)
	if err != nil {
		p.lastErr = "地址" + err.Error()
		return
	}
	val, err := parseUint16(p.writeValue)
	if err != nil {
		p.lastErr = "值" + err.Error()
		return
	}
	if !p.bank.SetHolding(addr, val) {
		p.lastErr = fmt.Sprintf("地址 %d 超出模拟区范围 (0~%d)", addr, p.bank.Size()-1)
		return
	}
	p.lastErr = ""
	p.logLine(fmt.Sprintf("SYS 已写入保持寄存器 [%d] = 0x%04X (%d)", addr, val, val))
	a.touch()
}

func (p *modbusSlavePage) writeCoil(a *App) {
	addr, err := parseUint16(p.writeAddr)
	if err != nil {
		p.lastErr = "地址" + err.Error()
		return
	}
	val, err := parseUint16(p.writeValue)
	if err != nil {
		p.lastErr = "值" + err.Error()
		return
	}
	on := val != 0
	if !p.bank.SetCoil(addr, on) {
		p.lastErr = fmt.Sprintf("地址 %d 超出模拟区范围 (0~%d)", addr, p.bank.Size()-1)
		return
	}
	p.lastErr = ""
	state := "OFF"
	if on {
		state = "ON"
	}
	p.logLine(fmt.Sprintf("SYS 已写入线圈 [%d] = %s", addr, state))
	a.touch()
}

func (p *modbusSlavePage) view(c *ui.Context, a *App) {
	pageTitle(c, "Modbus 从站模拟", "Modbus TCP / RTU / ASCII 从站，100 个线圈/离散量/保持寄存器/输入寄存器，配合主站页或其他主站联调")

	card(c, func() {
		cardHead(c, iconCpu, "从站设置")
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "从站类型", func() { ui.Segmented(c, &p.mode, "Modbus TCP", "Modbus RTU", "Modbus ASCII") })
			if p.mode == 0 {
				labeled(c, "监听地址", func() { ui.TextInput(c, &p.addr).Placeholder("0.0.0.0:502").Width(190) })
			} else {
				labeled(c, "串口", func() { ui.TextInput(c, &p.portName).Placeholder("COM3").Width(110) })
				labeled(c, "波特率", func() { ui.Select(c, &p.baud, baudChoices) })
				labeled(c, "数据位", func() { ui.Select(c, &p.dataBits, []string{"8", "7", "6", "5"}) })
				labeled(c, "校验", func() { ui.Select(c, &p.parity, []string{"无", "奇", "偶"}) })
				labeled(c, "停止位", func() { ui.Select(c, &p.stopBits, []string{"1", "2"}) })
			}
			labeled(c, "从站地址", func() { ui.TextInput(c, &p.unit).Width(80) })
			action(c, func() {
				if p.running() {
					if btn(c, iconStop, "停止从站").Clicked() {
						p.stop(a)
					}
				} else if primaryBtn(c, iconPlay, "启动从站").Clicked() {
					p.start(a)
				}
			})
			action(c, func() {
				if p.running() {
					pill(c, stOk, "运行中")
				} else {
					pill(c, stIdle, "未启动")
				}
			})
		})
		if p.lastErr != "" {
			ui.Row(c).FillWidth().Children(func() {
				ui.Text(c, p.lastErr).FontSize(12).TextColor(colRedDeep).Grow(1)
			})
		}
		note(c, iconInfo, "模拟区初值：输入寄存器 [i]=i，其余为 0。TCP 从站应答任意从站地址；RTU / ASCII 从站的从站地址填 0 应答所有地址，ASCII 帧在日志中以可读文本显示。")
	})

	card(c, func() {
		cardHead(c, iconSliders, "修改模拟区")
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "修改地址", func() { ui.TextInput(c, &p.writeAddr).Width(90) })
			labeled(c, "值 (0~65535 或 0x)", func() { ui.TextInput(c, &p.writeValue).Width(160) })
			action(c, func() {
				if btn(c, nil, "写保持寄存器").Clicked() {
					p.writeHolding(a)
				}
			})
			action(c, func() {
				if btn(c, nil, "写线圈 (值非 0 = 合)").Clicked() {
					p.writeCoil(a)
				}
			})
			action(c, func() {
				if ui.Checkbox(c, &p.autoInc, "输入寄存器每秒 +1").Changed() {
					p.syncBump(a)
				}
			})
		})
	})

	coils, discrete, holding, input := p.bank.Snapshot()
	n := len(holding)

	panelGrow(c, 2, iconLayers, "模拟数据区", func() {
		chip(c, fmt.Sprintf("%d 个点 · 地址 0~%d", n, n-1))
	}, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Segmented(c, &p.area, "线圈", "离散输入", "保持寄存器", "输入寄存器")
		})
		switch p.area {
		case 0, 1:
			tableHead(c, func() {
				th(c, "地址").Width(70)
				th(c, "状态").Width(120)
				th(c, "值").Grow(1)
			})
			ui.List(c, nil, n, func(i int) {
				v := coils[i]
				if p.area == 1 {
					v = discrete[i]
				}
				row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(3, 10).Radius(6)
				row.Children(func() {
					ui.Text(c, fmt.Sprintf("%4d", i)).Font("monospace").FontSize(12).TextColor(colMuted).Width(70)
					ui.Row(c).Width(120).Children(func() { coilPill(c, v) })
					if v {
						ui.Text(c, "1").Font("monospace").FontSize(12).TextColor(colInkSoft).Grow(1)
					} else {
						ui.Text(c, "0").Font("monospace").FontSize(12).TextColor(colMuted).Grow(1)
					}
				})
				if row.Hovered() {
					row.Background(colField)
				}
			}).Grow(1).FillWidth()
		default:
			tableHead(c, func() {
				th(c, "地址").Width(70)
				th(c, "十六进制").Width(100)
				th(c, "十进制").Width(80)
				th(c, "二进制").Grow(1)
			})
			ui.List(c, nil, n, func(i int) {
				v := holding[i]
				if p.area == 3 {
					v = input[i]
				}
				row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(3, 10).Radius(6)
				row.Children(func() {
					ui.Text(c, fmt.Sprintf("%4d", i)).Font("monospace").FontSize(12).TextColor(colMuted).Width(70)
					ui.Text(c, fmt.Sprintf("0x%04X", v)).Font("monospace").FontSize(12).FontWeight(600).TextColor(colAccentDeep).Width(100)
					ui.Text(c, fmt.Sprintf("%d", v)).Font("monospace").FontSize(12).TextColor(colInk).Width(80)
					ui.Text(c, fmt.Sprintf("%016b", v)).Font("monospace").FontSize(12).TextColor(colMuted).Grow(1).Selectable()
				})
				if row.Hovered() {
					row.Background(colField)
				}
			}).Grow(1).FillWidth()
		}
	})

	p.mu.Lock()
	logs := append([]string(nil), p.logs...)
	p.mu.Unlock()
	consolePanel(c, iconTerminal, "通讯日志", logs, &p.logState, "尚无通讯记录。启动从站后，主站的请求帧、应答帧和处理结果会显示在这里。")
}

// coilPill shows a coil or discrete input's ON/OFF state as a capsule.
func coilPill(c *ui.Context, on bool) {
	if on {
		pill(c, stOk, "ON · 1")
	} else {
		pill(c, stIdle, "OFF · 0")
	}
}
