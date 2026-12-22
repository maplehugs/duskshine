package core

import (
	"os/exec"
	"syscall"
)

// quiet keeps console programs (sunshine.exe) from flashing a window under the GUI app.
func quiet(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd
}
