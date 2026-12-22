//go:build !windows

package core

import "os"

// rawMachineID is systemd/dbus's machine id (Linux); other systems have none here.
func rawMachineID() string {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if b, err := os.ReadFile(p); err == nil {
			return string(b)
		}
	}
	return ""
}
