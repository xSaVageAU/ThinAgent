package sdk

import (
	"os/exec"
	"syscall"
)

// HideWindow keeps cmd from opening a console window. The app has no console of
// its own, so any console program it starts would otherwise flash one.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
