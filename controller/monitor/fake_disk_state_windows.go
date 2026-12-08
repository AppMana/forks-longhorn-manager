package monitor

// The disk states the fake disk monitor and its tests report: the SPDK
// engine's DiskState values, whose package does not build for Windows.
// fake_disk_state_test.go holds them equal on Linux.
const (
	fakeDiskStateReady    = "ready"
	fakeDiskStateCreating = "creating"
	fakeDiskStateError    = "error"
)
