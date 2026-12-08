//go:build !windows

package monitor

import (
	"testing"

	spdkdisk "github.com/longhorn/longhorn-spdk-engine/pkg/spdk"
)

func TestFakeDiskStatesAreSPDKDiskStates(t *testing.T) {
	for got, want := range map[string]spdkdisk.DiskState{
		fakeDiskStateReady:    spdkdisk.DiskStateReady,
		fakeDiskStateCreating: spdkdisk.DiskStateCreating,
		fakeDiskStateError:    spdkdisk.DiskStateError,
	} {
		if got != string(want) {
			t.Errorf("fake disk state %q, want %q", got, want)
		}
	}
}
