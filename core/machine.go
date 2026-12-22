package core

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// machineID identifies this computer across reinstalls and renames, so the
// server can replace its old entry instead of listing the same pc twice. Only
// a hash leaves the machine. Empty when the OS doesn't offer one.
func machineID() string {
	id := strings.TrimSpace(rawMachineID())
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("duskshine-machine:" + id))
	return hex.EncodeToString(sum[:16])
}
