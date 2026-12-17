package mqttx

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func waitCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestBrokerAndClient(t *testing.T) {
	port := freePort(t)
	broker := NewBroker()
	var logs []string
	var logMu sync.Mutex
	broker.OnLog = func(s string) { logMu.Lock(); logs = append(logs, s); logMu.Unlock() }
	if err := broker.Start(port); err != nil {
		t.Fatal(err)
	}
	defer broker.Stop()
	if !broker.Running() || broker.Port() != port {
		t.Fatalf("broker state: running=%v port=%d", broker.Running(), broker.Port())
	}

	sub := NewClient()
	var mu sync.Mutex
	var got []Message
	sub.OnMessage = func(m Message) {
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
	}
	var states []bool
	sub.OnState = func(connected bool, text string) {
		mu.Lock()
		states = append(states, connected)
		mu.Unlock()
	}
	url := fmt.Sprintf("tcp://127.0.0.1:%d", port)
	if err := sub.Connect(ClientConfig{Broker: url, ClientID: "engtool-test-sub", KeepAlive: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	defer sub.Disconnect()
	if !sub.Connected() {
		t.Fatal("subscriber should be connected")
	}
	if err := sub.Subscribe("bench/#", 1); err != nil {
		t.Fatal(err)
	}

	pub := NewClient()
	if err := pub.Connect(ClientConfig{Broker: url, ClientID: "engtool-test-pub"}); err != nil {
		t.Fatal(err)
	}
	defer pub.Disconnect()
	if err := pub.Publish("bench/temp", []byte("23.5"), 1, false); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "message delivery", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1
	})
	mu.Lock()
	m := got[0]
	mu.Unlock()
	if m.Topic != "bench/temp" || string(m.Payload) != "23.5" {
		t.Fatalf("message = %+v", m)
	}

	// Subscribing after connecting works, and bad input is rejected.
	if err := sub.Subscribe("", 0); err == nil {
		t.Error("empty topic should fail")
	}
	if err := sub.Subscribe("x", 3); err == nil {
		t.Error("qos 3 should fail")
	}
	if err := pub.Publish("", nil, 0, false); err == nil {
		t.Error("empty publish topic should fail")
	}
	if err := broker.Start(port); err == nil {
		t.Error("starting twice should fail")
	}

	if err := broker.Stop(); err != nil {
		t.Fatal(err)
	}
	if broker.Running() {
		t.Error("broker should be stopped")
	}
	// Starting again after Stop works.
	if err := broker.Start(port); err != nil {
		t.Fatalf("restart broker: %v", err)
	}
	logMu.Lock()
	n := len(logs)
	logMu.Unlock()
	if n == 0 {
		t.Error("expected broker log lines")
	}
}
