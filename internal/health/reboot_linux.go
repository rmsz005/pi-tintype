package health

import "golang.org/x/sys/unix"

// rebootNow restarts the machine at once (root or CAP_SYS_BOOT).
func rebootNow() error { return unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART) }
