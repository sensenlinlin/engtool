package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"atomgit.com/sensenlin91/engtool/internal/codec"
	"atomgit.com/sensenlin91/engtool/internal/proto/mqttx"
)

func stampLine(text string) string {
	return time.Now().Format("15:04:05.000") + " " + text + "\n"
}

func payloadText(b []byte) string {
	printable := true
	for _, r := range string(b) {
		if r != '\n' && r != '\r' && r != '\t' && !unicode.IsPrint(r) {
			printable = false
			break
		}
	}
	if printable && len(b) > 0 {
		one := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r", ""), "\n", " ")
		return one + "   [" + codec.EncodeHex(b) + "]"
	}
	return codec.EncodeHex(b)
}

func pushLog(logs *[]string, line string, max int) {
	*logs = append(*logs, stampLine(line))
	if len(*logs) > max {
		*logs = append([]string(nil), (*logs)[len(*logs)-max:]...)
	}
}

// ---------------------------------------------------------------------------
// MQTT client page

var mqttProtocols = []string{"tcp", "ssl", "ws", "wss"}

func mqttDefaultPort(proto string) string {
	switch proto {
	case "ssl":
		return "8883"
	case "ws":
		return "8083"
	case "wss":
		return "8084"
	default:
		return "1883"
	}
}

// mqttBrokerURL combines the protocol dropdown with the server field.
// A pasted URL carrying its own scheme wins; otherwise a missing port is
// filled with the scheme's usual default, and ws/wss without a path get
// /mqtt (what EMQX, mosquitto and most brokers expose for websockets).
func mqttBrokerURL(proto, addr string) string {
	proto = strings.ToLower(strings.TrimSpace(proto))
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if strings.Contains(addr, "://") {
		return addr
	}
	if proto == "" {
		proto = "tcp"
	}
	hostport, path := addr, ""
	if i := strings.Index(addr, "/"); i >= 0 {
		hostport, path = addr[:i], addr[i:]
	}
	if _, _, err := net.SplitHostPort(hostport); err != nil {
		hostport = net.JoinHostPort(strings.Trim(hostport, "[]"), mqttDefaultPort(proto))
	}
	if path == "" && (proto == "ws" || proto == "wss") {
		path = "/mqtt"
	}
	return proto + "://" + hostport + path
}

type mqttClientPage struct {
	app *App

	proto      string
	broker     string
	clientID   string
	username   string
	password   string
	subTopic   string
	subQoS     string
	pubTopic   string
	pubPayload string
	pubMode    int // 0 ASCII, 1 HEX
	pubQoS     string
	retain     bool

	client *mqttx.Client

	mu       sync.Mutex
	messages []mqttx.Message
	logs     []string

	msgState ui.ListState
	logState ui.ListState
}

func newMQTTClientPage(a *App) *mqttClientPage {
	p := &mqttClientPage{
		app:        a,
		proto:      "tcp",
		broker:     "127.0.0.1:1883",
		clientID:   "engtool-client",
		subTopic:   "bench/#",
		subQoS:     "0",
		pubTopic:   "bench/test",
		pubQoS:     "0",
		pubPayload: "hello",
	}
	p.msgState.FollowEnd = true
	p.logState.FollowEnd = true
	cl := mqttx.NewClient()
	cl.OnMessage = func(m mqttx.Message) {
		p.mu.Lock()
		p.messages = append(p.messages, m)
		if len(p.messages) > 500 {
			p.messages = append([]mqttx.Message(nil), p.messages[len(p.messages)-500:]...)
		}
		p.mu.Unlock()
		a.touch()
	}
	cl.OnState = func(connected bool, text string) {
		p.mu.Lock()
		pushLog(&p.logs, "SYS "+text, 300)
		p.mu.Unlock()
		a.touch()
	}
	p.client = cl
	return p
}

func (p *mqttClientPage) log(text string) {
	p.mu.Lock()
	pushLog(&p.logs, text, 300)
	p.mu.Unlock()
	p.app.touch()
}

func (p *mqttClientPage) view(c *ui.Context, a *App) {
	pageTitle(c, "MQTT 客户端", "连接 Broker、订阅主题、发布消息并查看收到的报文")

	connected := p.client.Connected()
	card(c, func() {
		cardHead(c, iconRadio, "Broker 连接")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "协议", func() { ui.Select(c, &p.proto, mqttProtocols).Width(88) })
			labeled(c, "Broker 地址（主机[:端口]）", func() { ui.TextInput(c, &p.broker).Placeholder("127.0.0.1:1883").Width(180) })
			labeled(c, "Client ID", func() { ui.TextInput(c, &p.clientID).Width(130) })
			labeled(c, "用户名（可选）", func() { ui.TextInput(c, &p.username).Width(96) })
			labeled(c, "密码（可选）", func() { ui.TextInput(c, &p.password).Width(96) })
			action(c, func() {
				if connected {
					if btn(c, iconStop, "断开").Clicked() {
						p.client.Disconnect()
						p.log("SYS 已断开")
					}
				} else if primaryBtn(c, iconPlug, "连接").Clicked() {
					p.connect(a)
				}
			})
			action(c, func() {
				if connected {
					pill(c, stOk, "已连接")
				} else {
					pill(c, stIdle, "未连接")
				}
			})
		})
		note(c, iconInfo, "协议：tcp 默认 1883、ssl 8883、ws 8083、wss 8084；地址填 主机[:端口][/路径]，WebSocket 默认路径 /mqtt，也可直接粘贴完整 URL。")
	})

	card(c, func() {
		cardHead(c, iconMessage, "订阅与发布")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "订阅主题", func() { ui.TextInput(c, &p.subTopic).Placeholder("bench/#").Width(170) })
			labeled(c, "QoS", func() { ui.Select(c, &p.subQoS, []string{"0", "1", "2"}).Width(72) })
			action(c, func() {
				if btn(c, iconPlus, "订阅").Clicked() {
					qos, _ := strconv.Atoi(p.subQoS)
					if err := p.client.Subscribe(strings.TrimSpace(p.subTopic), byte(qos)); err != nil {
						p.log("ERR 订阅失败: " + err.Error())
					} else {
						p.log("SYS 订阅成功: " + strings.TrimSpace(p.subTopic) + " QoS " + p.subQoS)
					}
				}
			})
		})
		ui.Divider(c).Background(colBorderSoft)
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			labeled(c, "发布主题", func() { ui.TextInput(c, &p.pubTopic).Placeholder("bench/test").Width(170) })
			labeled(c, "QoS", func() { ui.Select(c, &p.pubQoS, []string{"0", "1", "2"}).Width(72) })
			action(c, func() { ui.Checkbox(c, &p.retain, "保留消息") })
			labeled(c, "内容格式", func() { ui.Segmented(c, &p.pubMode, "ASCII", "HEX") })
			labeled(c, "发布内容", func() { ui.TextInput(c, &p.pubPayload).Width(210) })
			action(c, func() {
				if primaryBtn(c, iconSend, "发布").Clicked() {
					p.publish(a)
				}
			})
		})
	})

	p.mu.Lock()
	msgs := append([]mqttx.Message(nil), p.messages...)
	lines := append([]string(nil), p.logs...)
	p.mu.Unlock()

	ui.Column(c).Grow(1).FillWidth().Gap(12).Children(func() {
		panel(c, iconLayers, "收到的消息", func() { chip(c, fmt.Sprintf("%d 条", len(msgs))) }, func() {
			if len(msgs) == 0 {
				emptyState(c, iconMessage, "尚无消息", "连接并订阅主题后，Broker 推送或本页发布的消息会显示在这里。")
				return
			}
			ui.List(c, &p.msgState, len(msgs), func(i int) {
				m := msgs[i]
				row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(4, 6).Radius(6)
				row.Children(func() {
					ui.Text(c, m.Time.Format("15:04:05.000")).Font("monospace").FontSize(12).TextColor(colFaint).Width(96)
					ui.Text(c, m.Topic).Font("monospace").FontSize(12).FontWeight(600).TextColor(colAccentDeep).MaxWidth(220).SingleLine()
					ui.Row(c).Padding(0, 6).Radius(4).Background(colField).Children(func() {
						ui.Text(c, fmt.Sprintf("QoS%d", m.QoS)).Font("monospace").FontSize(11).FontWeight(600).TextColor(colMuted)
					})
					if m.Retained {
						ui.Row(c).Padding(0, 6).Radius(4).Background(ui.RGBA(217, 119, 6, 0.13)).Children(func() {
							ui.Text(c, "retained").Font("monospace").FontSize(11).FontWeight(600).TextColor(colAmberDeep)
						})
					}
					ui.Text(c, truncateLine(payloadText(m.Payload))).Font("monospace").FontSize(12).TextColor(colInkSoft).Grow(1).SingleLine()
				})
				if row.Hovered() {
					row.Background(colField)
				}
			}).Grow(1).FillWidth()
		})
		consolePanel(c, iconTerminal, "连接与操作日志", lines, &p.logState, "尚无日志。连接 Broker 后的状态变化与错误会显示在这里。")
	})
}

func (p *mqttClientPage) connect(a *App) {
	target := mqttBrokerURL(p.proto, p.broker)
	if target == "" {
		p.log("ERR Broker 地址不能为空")
		return
	}
	cfg := mqttx.ClientConfig{
		Broker:       target,
		ClientID:     strings.TrimSpace(p.clientID),
		Username:     p.username,
		Password:     p.password,
		KeepAlive:    30 * time.Second,
		CleanSession: true,
	}
	p.log("SYS 正在连接 " + cfg.Broker + " …")
	go func() {
		if err := p.client.Connect(cfg); err != nil {
			p.log("ERR 连接失败: " + err.Error())
			return
		}
		p.log("SYS 连接成功")
	}()
}

func (p *mqttClientPage) publish(a *App) {
	data, err := codec.ParseInput(p.pubPayload, codecMode(p.pubMode))
	if err != nil {
		p.log("ERR 发布内容无效: " + err.Error())
		return
	}
	qos, _ := strconv.Atoi(p.pubQoS)
	topic := strings.TrimSpace(p.pubTopic)
	if err := p.client.Publish(topic, data, byte(qos), p.retain); err != nil {
		p.log("ERR 发布失败: " + err.Error())
		return
	}
	p.log(fmt.Sprintf("TX  %s QoS%d  %s", topic, qos, payloadText(data)))
}

// ---------------------------------------------------------------------------
// MQTT broker page

type mqttBrokerPage struct {
	app    *App
	port   string
	broker *mqttx.Broker

	mu       sync.Mutex
	logs     []string
	lastErr  string
	logState ui.ListState
}

func newMQTTBrokerPage(a *App) *mqttBrokerPage {
	p := &mqttBrokerPage{app: a, port: "1883", broker: mqttx.NewBroker()}
	p.logState.FollowEnd = true
	p.broker.OnLog = func(text string) {
		p.mu.Lock()
		pushLog(&p.logs, "SYS "+text, 300)
		p.mu.Unlock()
		a.touch()
	}
	return p
}

func (p *mqttBrokerPage) view(c *ui.Context, a *App) {
	pageTitle(c, "MQTT Broker", "内置 MQTT 3.1.1/5.0 Broker（mochi-mqtt），现场联调时给设备或客户端当服务端")

	running := p.broker.Running()
	p.mu.Lock()
	lastErr := p.lastErr
	p.mu.Unlock()

	card(c, func() {
		cardHead(c, iconRadio, "Broker 设置")
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			labeled(c, "监听端口", func() { ui.TextInput(c, &p.port).Placeholder("1883").Width(100) })
			action(c, func() {
				if running {
					if btn(c, iconStop, "停止 Broker").Clicked() {
						if err := p.broker.Stop(); err != nil {
							p.mu.Lock()
							p.lastErr = err.Error()
							p.mu.Unlock()
						}
						a.touch()
					}
				} else if primaryBtn(c, iconPlay, "启动 Broker").Clicked() {
					port, err := strconv.Atoi(strings.TrimSpace(p.port))
					if err != nil {
						err = fmt.Errorf("端口无效: %q", p.port)
					} else {
						err = p.broker.Start(port)
					}
					p.mu.Lock()
					if err != nil {
						p.lastErr = err.Error()
					} else {
						p.lastErr = ""
					}
					p.mu.Unlock()
					a.touch()
				}
			})
			action(c, func() {
				if running {
					pill(c, stOk, fmt.Sprintf("运行中 · 监听 :%d", p.broker.Port()))
				} else {
					pill(c, stIdle, "已停止")
				}
			})
		})
		if lastErr != "" {
			ui.Row(c).FillWidth().Children(func() {
				ui.Text(c, lastErr).FontSize(12).TextColor(colRedDeep).Grow(1)
			})
		}
		note(c, iconInfo, "本页启动的 Broker 监听所有网卡的指定端口，不校验用户名密码；停止后释放端口。配合“MQTT 客户端”页（协议选 tcp、地址填 127.0.0.1:端口）即可自测。")
	})

	p.mu.Lock()
	lines := append([]string(nil), p.logs...)
	p.mu.Unlock()
	consolePanel(c, iconTerminal, "Broker 日志", lines, &p.logState, "尚未启动。填写端口后点“启动 Broker”。")
}
