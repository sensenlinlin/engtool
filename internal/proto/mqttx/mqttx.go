// Package mqttx wraps the MQTT client and the embeddable MQTT broker used
// by EngTool's protocol pages.
package mqttx

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	pahomqtt "github.com/eclipse/paho.mqtt.golang"
	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

// Message is one message received from a subscription.
type Message struct {
	Time     time.Time
	Topic    string
	Payload  []byte
	QoS      byte
	Retained bool
}

// ClientConfig holds what the connection form edits.
type ClientConfig struct {
	Broker       string // e.g. tcp://127.0.0.1:1883
	ClientID     string // empty generates one
	Username     string
	Password     string
	KeepAlive    time.Duration // default 30s
	CleanSession bool
}

// Client is one MQTT client connection.
type Client struct {
	mu        sync.Mutex
	cli       pahomqtt.Client
	connected bool
	subs      map[string]byte
	OnMessage func(Message)
	OnState   func(connected bool, text string)
}

// NewClient returns a disconnected client.
func NewClient() *Client {
	return &Client{subs: make(map[string]byte)}
}

func randomID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "engtool-" + hex.EncodeToString(b)
}

func (c *Client) state(connected bool, text string) {
	c.mu.Lock()
	c.connected = connected
	c.mu.Unlock()
	if c.OnState != nil {
		c.OnState(connected, text)
	}
}

// Connected reports the connection state as last seen.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

// Connect dials the broker and waits for CONNACK (or an error).
func (c *Client) Connect(cfg ClientConfig) error {
	if strings.TrimSpace(cfg.Broker) == "" {
		return errors.New("broker 地址不能为空，例如 tcp://127.0.0.1:1883")
	}
	if !strings.Contains(cfg.Broker, "://") {
		cfg.Broker = "tcp://" + cfg.Broker
	}
	if cfg.ClientID == "" {
		cfg.ClientID = randomID()
	}
	if cfg.KeepAlive <= 0 {
		cfg.KeepAlive = 30 * time.Second
	}
	c.mu.Lock()
	old := c.cli
	c.cli = nil
	c.connected = false
	c.mu.Unlock()
	if old != nil {
		old.Disconnect(100)
	}
	opts := pahomqtt.NewClientOptions().
		AddBroker(cfg.Broker).
		SetClientID(cfg.ClientID).
		SetUsername(cfg.Username).
		SetPassword(cfg.Password).
		SetKeepAlive(cfg.KeepAlive).
		SetCleanSession(cfg.CleanSession).
		SetAutoReconnect(true).
		SetConnectTimeout(5 * time.Second).
		SetWriteTimeout(5 * time.Second).
		SetOrderMatters(false).
		SetOnConnectHandler(func(_ pahomqtt.Client) {
			// Re-subscribe after a reconnect; the wrapper remembers topics.
			c.mu.Lock()
			subs := make(map[string]byte, len(c.subs))
			for t, q := range c.subs {
				subs[t] = q
			}
			c.mu.Unlock()
			for t, q := range subs {
				c.subscribe(t, q)
			}
			c.state(true, "已连接 "+cfg.Broker)
		}).
		SetConnectionLostHandler(func(_ pahomqtt.Client, err error) {
			c.state(false, "连接断开: "+err.Error()+"（自动重连中）")
		})
	cli := pahomqtt.NewClient(opts)
	token := cli.Connect()
	if !token.WaitTimeout(6 * time.Second) {
		return errors.New("连接超时")
	}
	if err := token.Error(); err != nil {
		return fmt.Errorf("连接失败: %w", err)
	}
	c.mu.Lock()
	c.cli = cli
	c.connected = true
	c.mu.Unlock()
	return nil
}

// Disconnect closes the connection and stops reconnecting.
func (c *Client) Disconnect() {
	c.mu.Lock()
	cli := c.cli
	c.cli = nil
	c.connected = false
	c.mu.Unlock()
	if cli != nil {
		cli.Disconnect(250)
	}
}

func (c *Client) subscribe(topic string, qos byte) error {
	c.mu.Lock()
	cli := c.cli
	c.mu.Unlock()
	if cli == nil {
		return errors.New("未连接")
	}
	token := cli.Subscribe(topic, qos, func(_ pahomqtt.Client, m pahomqtt.Message) {
		msg := Message{Time: time.Now(), Topic: m.Topic(), Payload: append([]byte(nil), m.Payload()...), QoS: m.Qos(), Retained: m.Retained()}
		if c.OnMessage != nil {
			c.OnMessage(msg)
		}
	})
	if !token.WaitTimeout(5 * time.Second) {
		return errors.New("订阅超时")
	}
	return token.Error()
}

// Subscribe subscribes to a topic filter (wildcards + and # allowed) and
// remembers it for re-subscription after a reconnect.
func (c *Client) Subscribe(topic string, qos byte) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return errors.New("订阅主题不能为空")
	}
	if qos > 2 {
		return fmt.Errorf("QoS 只能是 0、1 或 2: %d", qos)
	}
	if err := c.subscribe(topic, qos); err != nil {
		return err
	}
	c.mu.Lock()
	c.subs[topic] = qos
	c.mu.Unlock()
	return nil
}

// Publish sends a message, waiting for the in-flight window to complete.
func (c *Client) Publish(topic string, payload []byte, qos byte, retained bool) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return errors.New("发布主题不能为空")
	}
	if qos > 2 {
		return fmt.Errorf("QoS 只能是 0、1 或 2: %d", qos)
	}
	c.mu.Lock()
	cli := c.cli
	c.mu.Unlock()
	if cli == nil {
		return errors.New("未连接")
	}
	token := cli.Publish(topic, qos, retained, payload)
	if !token.WaitTimeout(5 * time.Second) {
		return errors.New("发布超时")
	}
	return token.Error()
}

// Broker embeds a small MQTT broker (mochi-mqtt) for bench testing.
type Broker struct {
	mu      sync.Mutex
	srv     *mochi.Server
	port    int
	running bool

	// OnLog receives start/stop and error notes.
	OnLog func(text string)
}

// NewBroker returns a stopped broker.
func NewBroker() *Broker { return &Broker{} }

func (b *Broker) log(text string) {
	if b.OnLog != nil {
		b.OnLog(text)
	}
}

// Start listens on port (all interfaces, anonymous access allowed).
func (b *Broker) Start(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口无效: %d", port)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running {
		return errors.New("Broker 已在运行")
	}
	srv := mochi.New(&mochi.Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err := srv.AddHook(new(auth.AllowHook), nil); err != nil {
		return fmt.Errorf("初始化 Broker 失败: %w", err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "tcp", Address: fmt.Sprintf(":%d", port)})
	if err := srv.AddListener(tcp); err != nil {
		return fmt.Errorf("监听端口 %d 失败: %w", port, err)
	}
	b.srv = srv
	b.port = port
	b.running = true
	go func() {
		if err := srv.Serve(); err != nil {
			b.mu.Lock()
			stillRunning := b.running && b.srv == srv
			if stillRunning {
				b.running = false
			}
			b.mu.Unlock()
			if stillRunning {
				b.log("Broker 异常退出: " + err.Error())
			}
		}
	}()
	b.log(fmt.Sprintf("MQTT Broker 已启动，监听 :%d（允许匿名连接）", port))
	return nil
}

// Stop shuts the broker down.
func (b *Broker) Stop() error {
	b.mu.Lock()
	srv := b.srv
	wasRunning := b.running
	b.running = false
	b.srv = nil
	b.mu.Unlock()
	if !wasRunning || srv == nil {
		return nil
	}
	err := srv.Close()
	b.log("MQTT Broker 已停止")
	return err
}

// Running reports whether the broker is listening.
func (b *Broker) Running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.running
}

// Port is the port the broker was started on.
func (b *Broker) Port() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.port
}
