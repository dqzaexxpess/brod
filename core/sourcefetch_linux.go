package core

import (
	"os"
	"strings"
)

// osVersion — версия ядра Linux (на Android это тоже ядро Linux).
func osVersion() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
