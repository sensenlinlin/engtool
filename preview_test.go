package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestRenderPreviews renders pages headlessly and writes PNGs when
// ENGTOOL_PREVIEW_DIR is set. It is a development aid for checking layout
// without a window:
//
//	ENGTOOL_PREVIEW_DIR=../previews go test -run TestRenderPreviews .
func TestRenderPreviews(t *testing.T) {
	dir := os.Getenv("ENGTOOL_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set ENGTOOL_PREVIEW_DIR to render preview images")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	tt := ui.NewTester(a.view, 1280, 820)
	pages := []string{"probe", "serial", "tcpclient", "tcpserver", "udp", "mqttclient", "mqttbroker", "modbusrtu", "modbustcp", "modbusslave", "iecmaster", "iecslave", "ftpclient", "ftpserver"}
	for _, pg := range pages {
		a.page = pg
		tt.Frame()
		img := tt.Image()
		f, err := os.Create(filepath.Join(dir, pg+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}
	// Give a few pages realistic content so the lists are exercised too.
	a.page = "serial"
	a.serial.sendText = "AT+VER?\\r\\n"
	tt.Frame()
	f, _ := os.Create(filepath.Join(dir, "serial_filled.png"))
	if err := png.Encode(f, tt.Image()); err == nil {
		_ = f.Close()
	}
}
