package bluetooth

import (
	"os"
	"path/filepath"
	"strings"

	"conf/internal/domain"
)

const defaultRFKillDir = "/sys/class/rfkill"

// readRFKillState inspects Linux sysfs rfkill entries under dir (defaulting
// to /sys/class/rfkill) and reports the aggregated state across Bluetooth
// radios. It never terminates the process.
func readRFKillState(dir string) domain.BluetoothRFKillState {
	if dir == "" {
		dir = defaultRFKillDir
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return domain.BluetoothRFKillUnknown
	}

	found := false
	softBlocked := false
	for _, entry := range entries {
		entryDir := filepath.Join(dir, entry.Name())
		typBytes, err := os.ReadFile(filepath.Join(entryDir, "type"))
		if err != nil {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(string(typBytes)), "bluetooth") {
			continue
		}
		stateBytes, err := os.ReadFile(filepath.Join(entryDir, "state"))
		if err != nil {
			continue
		}
		found = true
		switch strings.TrimSpace(string(stateBytes)) {
		case "2":
			return domain.BluetoothRFKillHardBlocked
		case "0":
			softBlocked = true
		}
	}

	if !found {
		return domain.BluetoothRFKillUnknown
	}
	if softBlocked {
		return domain.BluetoothRFKillSoftBlocked
	}
	return domain.BluetoothRFKillUnblocked
}
