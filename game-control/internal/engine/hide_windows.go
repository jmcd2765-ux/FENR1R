package engine

import (
	"os/exec"
	"syscall"
)

// hide keeps a console window from flashing up.
func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x00000200} // no window, own Ctrl-C group
}
