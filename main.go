// EngTool is a bench-side engineering debugger: LAN probing, raw
// serial/TCP/UDP terminals with ASCII/HEX, timed send, recording and
// reconnect, plus MQTT, Modbus and IEC104 masters and simulators. The
// window is MyGo native UI drawn in Go.
package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	a := newApp()
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "EngTool 工程调试工具",
			Width:     1280,
			Height:    820,
			MinWidth:  1040,
			MinHeight: 660,
			StateKey:  "main",
			Content:   ui.View(a.view),
		})
		a.startTicker()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
