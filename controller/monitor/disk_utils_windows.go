package monitor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/sirupsen/logrus"
	"golang.org/x/sys/windows"

	lhns "github.com/longhorn/go-common-libs/ns"
	lhtypes "github.com/longhorn/go-common-libs/types"

	"github.com/longhorn/longhorn-manager/datastore"
	"github.com/longhorn/longhorn-manager/engineapi"
	longhorn "github.com/longhorn/longhorn-manager/k8s/pkg/apis/longhorn/v1beta2"
	"github.com/longhorn/longhorn-manager/util"
)

const uuidGenerationRetries = 20

func getDiskStat(diskType longhorn.DiskType, diskName, diskPath string, diskDriver longhorn.DiskDriver, client *DiskServiceClient) (*lhtypes.DiskStat, error) {
	if diskType != longhorn.DiskTypeFilesystem {
		return nil, fmt.Errorf("block-type disks require the V2 engine, which is not supported on Windows")
	}
	return lhns.GetDiskStat(diskPath)
}

func getDiskHealth(_ longhorn.DiskType, _ string, _ string, _ longhorn.DiskDriver, lastCollectedAt time.Time, _ *DiskServiceClient, _ logrus.FieldLogger) (map[string]longhorn.HealthData, time.Time, error) {
	return nil, lastCollectedAt, nil
}

func getDiskConfig(diskType longhorn.DiskType, _ string, diskPath string, _ longhorn.DiskDriver, _ *DiskServiceClient) (*util.DiskConfig, error) {
	if diskType != longhorn.DiskTypeFilesystem {
		return nil, fmt.Errorf("block-type disks require the V2 engine, which is not supported on Windows")
	}
	diskCfgFilePath := filepath.Join(diskPath, util.DiskConfigFile)
	output, err := lhns.ReadFileContent(diskCfgFilePath)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to read host disk config file %v", util.DiskConfigFile)
	}
	cfg := &util.DiskConfig{}
	if err := json.Unmarshal([]byte(output), cfg); err != nil {
		return nil, errors.Wrapf(err, "failed to unmarshal host %v content: %v", diskCfgFilePath, output)
	}
	cfg.State = diskStateReady
	return cfg, nil
}

func generateDiskConfig(diskType longhorn.DiskType, diskName, _ string, diskPath, _ string, _ *DiskServiceClient, ds *datastore.DataStore) (*util.DiskConfig, error) {
	if diskType != longhorn.DiskTypeFilesystem {
		return nil, fmt.Errorf("block-type disks require the V2 engine, which is not supported on Windows")
	}
	// A Windows disk path is not a mount point that has to exist beforehand.
	// The manager runs as a HostProcess container, so it creates the path
	// directly rather than as a host call.
	if err := os.MkdirAll(diskPath, 0755); err != nil {
		return nil, errors.Wrap(err, "failed to create Windows disk directory")
	}
	return generateFilesystemTypeDiskConfig(diskName, diskPath, ds)
}

func generateFilesystemTypeDiskConfig(diskName, diskPath string, ds *datastore.DataStore) (*util.DiskConfig, error) {
	var err error
	defer func() {
		err = errors.Wrapf(err, "failed to generate disk config for %v", diskPath)
	}()

	allDiskUUIDFirstFourCharSet, err := ds.GetAllDiskUUIDFirstFourChar()
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get all diskUUIDs first four char set")
	}

	uuid, err := generateUniqueFirstFourCharUUID(allDiskUUIDFirstFourCharSet)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to generate unique disk UUID")
	}

	cfg := &util.DiskConfig{
		DiskName: diskName,
		DiskUUID: uuid,
		State:    diskStateReady,
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal %+v", cfg)
	}

	diskCfgFilePath := filepath.Join(diskPath, util.DiskConfigFile)
	if _, err := lhns.GetFileInfo(diskCfgFilePath); err == nil {
		return nil, fmt.Errorf("disk config on %v exists, cannot override", diskCfgFilePath)
	}

	defer func() {
		if err != nil {
			if derr := lhns.DeletePath(diskCfgFilePath); derr != nil {
				err = errors.Wrapf(err, "cleaning up disk config file %v failed with error: %v", diskCfgFilePath, derr)
			}
		}
	}()

	if err := lhns.WriteFile(diskCfgFilePath, string(encoded)); err != nil {
		return nil, err
	}

	if _, err := lhns.CreateDirectory(filepath.Join(diskPath, util.ReplicaDirectory), time.Now()); err != nil {
		return nil, errors.Wrapf(err, "failed to create replica subdirectory %v", diskPath)
	}

	if err := lhns.SyncFile(diskCfgFilePath); err != nil {
		return nil, err
	}

	// Syncing the file does not persist its entry in the parent directory. The recorded disk UUID is later used to
	// tell an unmounted or replaced disk from a new one, so make sure the config file and the replica subdirectory
	// are not lost after a crash once the UUID is reported.
	if _, err = lhns.RunFunc(func() (interface{}, error) {
		return nil, syncDirectory(diskPath)
	}, 0); err != nil {
		return nil, errors.Wrapf(err, "failed to sync disk path %v", diskPath)
	}

	return cfg, nil
}

// syncDirectory flushes the directory entries of the given directory to the
// disk. Windows flushes a directory only through a handle opened for writing
// with FILE_FLAG_BACKUP_SEMANTICS; os.Open opens it read-only.
func syncDirectory(dirPath string) error {
	pathPtr, err := windows.UTF16PtrFromString(dirPath)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(pathPtr, windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: dirPath, Err: err}
	}
	defer func() {
		if errClose := windows.CloseHandle(handle); errClose != nil {
			logrus.WithError(errClose).Warnf("Failed to close directory %v", dirPath)
		}
	}()

	if err := windows.FlushFileBuffers(handle); err != nil {
		return &os.PathError{Op: "sync", Path: dirPath, Err: err}
	}
	return nil
}

func DeleteDisk(diskType longhorn.DiskType, diskName, diskUUID, diskPath, diskDriver string, client *engineapi.DiskService) error {
	if diskType == longhorn.DiskTypeFilesystem {
		return util.DeleteDiskPathReplicaSubdirectoryAndDiskCfgFile(diskPath)
	}
	return fmt.Errorf("block-type disks require the V2 engine, which is not supported on Windows")
}

func getSpdkReplicaInstanceNames(_ *DiskServiceClient, _ string, _ string, _ string) (map[string]string, error) {
	return nil, fmt.Errorf("SPDK replica discovery is not supported on Windows")
}

func generateUniqueFirstFourCharUUID(existing map[string]bool) (string, error) {
	for i := 0; i < uuidGenerationRetries; i++ {
		candidate := util.UUID()
		if !existing[candidate[:4]] {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("failed to generate a unique disk UUID")
}
