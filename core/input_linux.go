package core

import (
	_ "embed"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"
)

//go:embed 60-duskshine.rules
var inputRules string

// CanControl reports whether a hosted Sunshine may create the virtual mouse,
// keyboard and controllers. Without it, clients can see but not touch.
func CanControl() bool { return unix.Access("/dev/uinput", unix.R_OK|unix.W_OK) == nil }

// AllowControl installs the udev rule that grants it. The system asks for the
// administrator's password.
func AllowControl() error {
	cmd := exec.Command("pkexec", "sh", "-c", `set -e
cat > /etc/udev/rules.d/60-duskshine.rules
printf 'uinput\nuhid\n' > /etc/modules-load.d/duskshine.conf
modprobe uinput || true
modprobe uhid || true
udevadm control --reload-rules
udevadm trigger --property-match=DEVNAME=/dev/uinput --property-match=DEVNAME=/dev/uhid
udevadm settle --timeout=5 || true`)
	cmd.Stdin = strings.NewReader(inputRules)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("couldn't get permission: %w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
