//go:build windows

package probe

import (
	"os/exec"
	"syscall"
)

// createNoWindow asks Windows not to create a console for the child.
const createNoWindow = 0x08000000

// hideWindow keeps helper processes such as ping.exe in the background so
// a scan does not flash a trail of black console windows.
func hideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
