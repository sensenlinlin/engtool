package main

import (
	"fmt"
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

type mqttClientPage struct {
	app *App

	broker    string
	clientID  string
	username  string
	password  string
	subTopic  string
	subQoS    string
	pubTopic  string
	pubPayload string
	pubMode   int // 0 ASCII, 1 HEX
	pubQoS    string
	retain    bool

	client *mqttx.Client

	mu       sync.Mutex
	messages []mqttx.Message
	logs     []string

	msgState ui.ListState
	logState ui.ListState
}

func newMQTTClientPage(a *App) *mqttClientPage {
	p := &mqttClientPage{
		app:       a,
		broker:    "tcp://127.0.0.1:1883",
		clientID:  "engtool-client",
		subTopic:  "bench/#",
		subQoS:    "0",
		pubTopic:  "bench/test",
		pubQoS:    "0",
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
	t := c.Theme()
	pageTitle(c, "MQTT 客户端", "连接 Broker、订阅主题、发布消息并查看收到的报文")

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.broker).Label("Broker 地址").Placeholder("tcp://127.0.0.1:1883").Width(230)
			ui.TextInput(c, &p.clientID).Label("Client ID").Width(160)
			ui.TextInput(c, &p.username).Label("用户名（可选）").Width(120)
			ui.TextInput(c, &p.password).Label("密码（可选）").Width(120)
			if p.client.Connected() {
				if ui.Button(c, "断开").Clicked() {
					p.client.Disconnect()
					p.log("SYS 已断开")
				}
				ui.Text(c, "已连接").FontSize(13).TextColor(t.Success)
			} else {
				if ui.PrimaryButton(c, "连接").Clicked() {
					p.connect(a)
				}
				ui.Text(c, "未连接").FontSize(13).TextColor(t.TextMuted)
			}
		})
	})

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.subTopic).Label("订阅主题").Placeholder("bench/#").Width(190)
			ui.Select(c, &p.subQoS, []string{"0", "1", "2"}).Label("QoS")
			if ui.Button(c, "订阅").Clicked() {
				qos, _ := strconv.Atoi(p.subQoS)
				if err := p.client.Subscribe(strings.TrimSpace(p.subTopic), byte(qos)); err != nil {
					p.log("ERR 订阅失败: " + err.Error())
				} else {
					p.log("SYS 订阅成功: " + strings.TrimSpace(p.subTopic) + " QoS " + p.subQoS)
				}
			}
		})
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.pubTopic).Label("发布主题").Placeholder("bench/test").Width(190)
			ui.Select(c, &p.pubQoS, []string{"0", "1", "2"}).Label("QoS")
			ui.Checkbox(c, &p.retain, "保留消息")
			ui.Segmented(c, &p.pubMode, "ASCII", "HEX").Label("内容格式")
			ui.TextInput(c, &p.pubPayload).Label("发布内容").Width(260)
			if ui.PrimaryButton(c, "发布").Clicked() {
				p.publish(a)
			}
		})
	})

	p.mu.Lock()
	msgs := append([]mqttx.Message(nil), p.messages...)
	lines := append([]string(nil), p.logs...)
	p.mu.Unlock()

	ui.Column(c).Grow(1).FillWidth().Padding(8).Radius(10).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, fmt.Sprintf("收到的消息（%d）", len(msgs))).FontSize(12).Bold().Padding(0, 4, 4, 4)
		ui.List(c, &p.msgState, len(msgs), func(i int) {
			m := msgs[i]
			ret := ""
			if m.Retained {
				ret = " [retained]"
			}
			ui.Text(c, fmt.Sprintf("%s  %-18s QoS%d%s  %s", m.Time.Format("15:04:05.000"), m.Topic, m.QoS, ret, truncateLine(payloadText(m.Payload)))).
				Font("monospace").FontSize(12).Selectable().Padding(0, 2)
		}).Grow(1).FillWidth().Children(func() {
			if len(msgs) == 0 {
				ui.Text(c, "尚无消息。连接并订阅主题后，Broker 推送或本页发布的消息会显示在这里。").TextColor(t.TextMuted).FontSize(12).Padding(4)
			}
		})
		ui.Divider(c)
		ui.Text(c, "连接与操作日志").FontSize(12).Bold().Padding(0, 4, 4, 4)
		ui.List(c, &p.logState, len(lines), func(i int) {
			ui.Text(c, strings.TrimRight(lines[i], "\n")).Font("monospace").FontSize(12).Selectable().Padding(0, 2)
		}).Grow(1).FillWidth()
	})
}

func (p *mqttClientPage) connect(a *App) {
	cfg := mqttx.ClientConfig{
		Broker:       strings.TrimSpace(p.broker),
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
	t := c.Theme()
	pageTitle(c, "MQTT Broker", "内置 MQTT 3.1.1/5.0 Broker（mochi-mqtt），现场联调时给设备或客户端当服务端")

	card(c, func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &p.port).Label("监听端口").Placeholder("1883").Width(100)
			running := p.broker.Running()
			if running {
				if ui.Button(c, "停止 Broker").Clicked() {
					if err := p.broker.Stop(); err != nil {
						p.mu.Lock()
						p.lastErr = err.Error()
						p.mu.Unlock()
					}
					a.touch()
				}
				ui.Text(c, fmt.Sprintf("运行中 · 监听 :%d（允许匿名连接）", p.broker.Port())).FontSize(13).TextColor(t.Success)
			} else {
				if ui.PrimaryButton(c, "启动 Broker").Clicked() {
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
				ui.Text(c, "已停止").FontSize(13).TextColor(t.TextMuted)
			}
			p.mu.Lock()
			lastErr := p.lastErr
			p.mu.Unlock()
			if lastErr != "" {
				ui.Text(c, lastErr).FontSize(12).TextColor(t.Danger)
			}
		})
		hint(c, "本页启动的 Broker 监听所有网卡的指定端口，不校验用户名密码；停止后释放端口。配合“MQTT 客户端”页使用 tcp://127.0.0.1:端口 即可自测。")
	})

	p.mu.Lock()
	lines := append([]string(nil), p.logs...)
	p.mu.Unlock()
	logPanel(c, lines, &p.logState, "尚未启动。填写端口后点“启动 Broker”。")
}
