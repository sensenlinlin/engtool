//go:build !windows

package probe

import (
	"os/exec"
	"time"
)

func hideWindow(cmd *exec.Cmd) {}

// pingWindowsICMP only exists on Windows; the stub keeps the shared Ping
// code compiling everywhere (the runtime check prevents the call).
func pingWindowsICMP(host string, timeout time.Duration) (time.Duration, error, bool) {
	return 0, nil, false
}
