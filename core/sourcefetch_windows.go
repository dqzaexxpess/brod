package core

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// osVersion — версия Windows (RtlGetVersion, без манифест-зависимого GetVersionEx).
func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
