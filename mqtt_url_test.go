package main

import "testing"

func TestMQTTBrokerURL(t *testing.T) {
	cases := []struct {
		proto, addr, want string
	}{
		{"tcp", "127.0.0.1", "tcp://127.0.0.1:1883"},
		{"tcp", "127.0.0.1:1883", "tcp://127.0.0.1:1883"},
		{"ssl", "broker.example.com", "ssl://broker.example.com:8883"},
		{"ssl", "broker.example.com:8883", "ssl://broker.example.com:8883"},
		{"ws", "127.0.0.1", "ws://127.0.0.1:8083/mqtt"},
		{"ws", "127.0.0.1:8083", "ws://127.0.0.1:8083/mqtt"},
		{"wss", "broker.example.com", "wss://broker.example.com:8084/mqtt"},
		{"wss", "broker.example.com:8084/mqtt", "wss://broker.example.com:8084/mqtt"},
		{"tcp", "ws://127.0.0.1:8083/mqtt", "ws://127.0.0.1:8083/mqtt"},
		{"tcp", "127.0.0.1:1883/custom", "tcp://127.0.0.1:1883/custom"},
		{"ws", "::1", "ws://[::1]:8083/mqtt"},
		{"tcp", "  ", ""},
	}
	for _, c := range cases {
		if got := mqttBrokerURL(c.proto, c.addr); got != c.want {
			t.Errorf("mqttBrokerURL(%q, %q) = %q, want %q", c.proto, c.addr, got, c.want)
		}
	}
}
