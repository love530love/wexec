//go:build windows

package runner

import (
	"os/exec"
	"strconv"
	"syscall"
)

// setGroup puts the child in a new process group so signals sent to this console do not
// reach it, and so we control teardown instead of relying on console event propagation.
func setGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= 0x00000200 // CREATE_NEW_PROCESS_GROUP
}

// killTree must walk children: TerminateProcess kills one process only, which is why a
// timed-out dev server keeps holding its port after the harness "killed" it.
// taskkill /F /T /PID is the documented way to take the whole tree down.
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	k := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
	k.Stdout, k.Stderr = nil, nil
	_ = k.Run()
	// Fallback if taskkill is unavailable or blocked: at least stop the direct child.
	_ = cmd.Process.Kill()
}
