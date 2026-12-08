//go:build !windows

package monitor

import spdkdisk "github.com/longhorn/longhorn-spdk-engine/pkg/spdk"

// The disk states the fake disk monitor and its tests report.
var (
	fakeDiskStateReady    = string(spdkdisk.DiskStateReady)
	fakeDiskStateCreating = string(spdkdisk.DiskStateCreating)
	fakeDiskStateError    = string(spdkdisk.DiskStateError)
)
