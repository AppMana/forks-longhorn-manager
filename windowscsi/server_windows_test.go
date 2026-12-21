//go:build windows

package windowscsi

import (
	"context"
	"errors"
	"os"
	"testing"

	csipb "github.com/container-storage-interface/spec/lib/go/csi"
	diskapi "github.com/kubernetes-csi/csi-proxy/client/api/disk/v1"
	iscsiapi "github.com/kubernetes-csi/csi-proxy/client/api/iscsi/v1alpha2"
	volumeapi "github.com/kubernetes-csi/csi-proxy/client/api/volume/v2alpha1"
	longhornclient "github.com/longhorn/longhorn-manager/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeDiskClient struct {
	diskapi.DiskClient
	offlined []uint32
}

func (f *fakeDiskClient) SetDiskState(_ context.Context, req *diskapi.SetDiskStateRequest, _ ...grpc.CallOption) (*diskapi.SetDiskStateResponse, error) {
	if !req.IsOnline {
		f.offlined = append(f.offlined, req.DiskNumber)
	}
	return &diskapi.SetDiskStateResponse{}, nil
}

type fakeVolumeClient struct {
	volumeapi.VolumeClient
	volumeID   string
	diskNumber uint32
}

func (f *fakeVolumeClient) GetVolumeIDFromTargetPath(_ context.Context, _ *volumeapi.GetVolumeIDFromTargetPathRequest, _ ...grpc.CallOption) (*volumeapi.GetVolumeIDFromTargetPathResponse, error) {
	return &volumeapi.GetVolumeIDFromTargetPathResponse{VolumeId: f.volumeID}, nil
}

func (f *fakeVolumeClient) UnmountVolume(_ context.Context, _ *volumeapi.UnmountVolumeRequest, _ ...grpc.CallOption) (*volumeapi.UnmountVolumeResponse, error) {
	f.volumeID = ""
	return &volumeapi.UnmountVolumeResponse{}, nil
}

func (f *fakeVolumeClient) GetDiskNumberFromVolumeID(_ context.Context, _ *volumeapi.GetDiskNumberFromVolumeIDRequest, _ ...grpc.CallOption) (*volumeapi.GetDiskNumberFromVolumeIDResponse, error) {
	return &volumeapi.GetDiskNumberFromVolumeIDResponse{DiskNumber: f.diskNumber}, nil
}

type fakeISCSIClient struct {
	iscsiapi.IscsiClient
	portals       []*iscsiapi.TargetPortal
	disconnected  []string
	disconnectErr error
	activeDisks   []string
}

func (f *fakeISCSIClient) ListTargetPortals(_ context.Context, _ *iscsiapi.ListTargetPortalsRequest, _ ...grpc.CallOption) (*iscsiapi.ListTargetPortalsResponse, error) {
	return &iscsiapi.ListTargetPortalsResponse{TargetPortals: f.portals}, nil
}

func (f *fakeISCSIClient) DisconnectTarget(_ context.Context, req *iscsiapi.DisconnectTargetRequest, _ ...grpc.CallOption) (*iscsiapi.DisconnectTargetResponse, error) {
	if f.disconnectErr != nil {
		return nil, f.disconnectErr
	}
	f.disconnected = append(f.disconnected, req.TargetPortal.GetTargetAddress()+"|"+req.GetIqn())
	return &iscsiapi.DisconnectTargetResponse{}, nil
}

func (f *fakeISCSIClient) GetTargetDisks(_ context.Context, _ *iscsiapi.GetTargetDisksRequest, _ ...grpc.CallOption) (*iscsiapi.GetTargetDisksResponse, error) {
	return &iscsiapi.GetTargetDisksResponse{DiskIDs: f.activeDisks}, nil
}

func TestNodeUnstageVolumeDisconnectsWhenControllerDetachingClearedHostID(t *testing.T) {
	iscsi := &fakeISCSIClient{
		portals: []*iscsiapi.TargetPortal{{TargetAddress: "192.0.2.21", TargetPort: 3260}},
	}
	srv := &Server{
		nodeID: "windows-2",
		disk:   &fakeDiskClient{},
		volume: &fakeVolumeClient{volumeID: `\\?\Volume{abc}\`, diskNumber: 1},
		iscsi:  iscsi,
		lookupVolumeFn: func(id string) (*longhornclient.Volume, error) {
			return &longhornclient.Volume{
				Name:  id,
				State: "detaching",
				Controllers: []longhornclient.Controller{{
					HostId:   "",
					Endpoint: "iscsi://192.0.2.21:3260/iqn.2019-10.io.longhorn:" + id + "/1",
				}},
			}, nil
		},
	}
	_, err := srv.NodeUnstageVolume(context.Background(), &csipb.NodeUnstageVolumeRequest{
		VolumeId:          "pvc-6d871008-2b82-4b6e-bb07-1bc132bc8c97",
		StagingTargetPath: `C:\var\lib\k0s\kubelet\plugins\kubernetes.io\csi\driver.longhorn.io\globalmount`,
	})
	if err != nil {
		t.Fatalf("NodeUnstageVolume returned unexpected error: %v", err)
	}
	want := "192.0.2.21|iqn.2019-10.io.longhorn:pvc-6d871008-2b82-4b6e-bb07-1bc132bc8c97"
	if len(iscsi.disconnected) == 0 || iscsi.disconnected[0] != want {
		t.Fatalf("DisconnectTarget calls = %v, want [%s]", iscsi.disconnected, want)
	}
}

func TestNodeUnstageVolumeDisconnectsViaRegisteredPortalWhenVolumeAlreadyDeleted(t *testing.T) {
	iscsi := &fakeISCSIClient{
		portals: []*iscsiapi.TargetPortal{{TargetAddress: "192.0.2.21", TargetPort: 3260}},
	}
	srv := &Server{
		nodeID: "windows-2",
		disk:   &fakeDiskClient{},
		volume: &fakeVolumeClient{},
		iscsi:  iscsi,
		lookupVolumeFn: func(string) (*longhornclient.Volume, error) {
			return nil, nil
		},
	}
	_, err := srv.NodeUnstageVolume(context.Background(), &csipb.NodeUnstageVolumeRequest{
		VolumeId:          "vol_deleted_1",
		StagingTargetPath: `C:\var\lib\k0s\kubelet\plugins\kubernetes.io\csi\driver.longhorn.io\globalmount`,
	})
	if err != nil {
		t.Fatalf("NodeUnstageVolume returned unexpected error: %v", err)
	}
	want := "192.0.2.21|iqn.2019-10.io.longhorn:vol:deleted:1"
	if len(iscsi.disconnected) != 1 || iscsi.disconnected[0] != want {
		t.Fatalf("DisconnectTarget calls = %v, want [%s]", iscsi.disconnected, want)
	}
}

func TestNodeUnstageVolumeFailsWhenDisconnectLeavesActiveDisks(t *testing.T) {
	iscsi := &fakeISCSIClient{
		portals:       []*iscsiapi.TargetPortal{{TargetAddress: "192.0.2.21", TargetPort: 3260}},
		disconnectErr: errors.New("target busy"),
		activeDisks:   []string{"1"},
	}
	srv := &Server{
		nodeID: "windows-2",
		disk:   &fakeDiskClient{},
		volume: &fakeVolumeClient{},
		iscsi:  iscsi,
		lookupVolumeFn: func(string) (*longhornclient.Volume, error) {
			return nil, nil
		},
	}
	_, err := srv.NodeUnstageVolume(context.Background(), &csipb.NodeUnstageVolumeRequest{
		VolumeId:          "vol-busy",
		StagingTargetPath: `C:\var\lib\k0s\kubelet\plugins\kubernetes.io\csi\driver.longhorn.io\globalmount`,
	})
	if status.Code(err) != codes.Internal {
		t.Fatalf("NodeUnstageVolume err = %v, want codes.Internal when iSCSI session still has active disks", err)
	}
}

func TestNodeUnstageVolumeSucceedsIdempotentlyWhenTargetAlreadyDisconnected(t *testing.T) {
	iscsi := &fakeISCSIClient{
		portals:       []*iscsiapi.TargetPortal{{TargetAddress: "192.0.2.21", TargetPort: 3260}},
		disconnectErr: errors.New("The target is not connected"),
		activeDisks:   nil,
	}
	srv := &Server{
		nodeID: "windows-2",
		disk:   &fakeDiskClient{},
		volume: &fakeVolumeClient{},
		iscsi:  iscsi,
		lookupVolumeFn: func(string) (*longhornclient.Volume, error) {
			return nil, nil
		},
	}
	if _, err := srv.NodeUnstageVolume(context.Background(), &csipb.NodeUnstageVolumeRequest{
		VolumeId:          "vol-already-gone",
		StagingTargetPath: `C:\var\lib\k0s\kubelet\plugins\kubernetes.io\csi\driver.longhorn.io\globalmount`,
	}); err != nil {
		t.Fatalf("NodeUnstageVolume should be idempotent when target is already disconnected, got: %v", err)
	}
}

func TestWindowsPathUsesDiscoveredSystemDrive(t *testing.T) {
	t.Setenv("SystemDrive", "D:")
	if got, want := windowsPath("/var/lib/kubelet/plugins/driver/globalmount"), `D:\var\lib\kubelet\plugins\driver\globalmount`; got != want {
		t.Fatalf("windowsPath() = %q, want %q", got, want)
	}
}

func TestWindowsPathPreservesExplicitDrive(t *testing.T) {
	t.Setenv("SystemDrive", "D:")
	if got, want := windowsPath("C:/var/lib/kubelet"), `C:\var\lib\kubelet`; got != want {
		t.Fatalf("windowsPath() = %q, want %q", got, want)
	}
}

func TestWindowsPathFallsBackToSystemRoot(t *testing.T) {
	if err := os.Unsetenv("SystemDrive"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SystemRoot", `E:\Windows`)
	if got, want := windowsPath(`/var/lib/kubelet`), `E:\var\lib\kubelet`; got != want {
		t.Fatalf("windowsPath() = %q, want %q", got, want)
	}
}

func TestTargetListContainsIsCaseInsensitive(t *testing.T) {
	targets := []string{"iqn.2026-07.io.longhorn:one", "IQN.2026-07.IO.LONGHORN:TWO"}
	if !targetListContains(targets, "iqn.2026-07.io.longhorn:two") {
		t.Fatal("targetListContains did not find an existing target case-insensitively")
	}
	if targetListContains(targets, "iqn.2026-07.io.longhorn:missing") {
		t.Fatal("targetListContains found a target that was not present")
	}
}
