package controller

import (
	"context"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"

	corev1 "k8s.io/api/core/v1"
	apiextensionsfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/kubernetes/pkg/controller"

	"github.com/longhorn/longhorn-manager/datastore"
	"github.com/longhorn/longhorn-manager/types"
	"github.com/longhorn/longhorn-manager/util"

	longhorn "github.com/longhorn/longhorn-manager/k8s/pkg/apis/longhorn/v1beta2"
	lhfake "github.com/longhorn/longhorn-manager/k8s/pkg/client/clientset/versioned/fake"
)

func newMixedOSTestDataStore(t *testing.T) (*datastore.DataStore, *fake.Clientset, *lhfake.Clientset, *util.InformerFactories) {
	t.Helper()
	kubeClient := fake.NewSimpleClientset()                    // nolint: staticcheck
	lhClient := lhfake.NewSimpleClientset()                    // nolint: staticcheck
	extensionsClient := apiextensionsfake.NewSimpleClientset() // nolint: staticcheck
	informerFactories := util.NewInformerFactories(TestNamespace, kubeClient, lhClient, controller.NoResyncPeriodFunc())
	ds := datastore.NewDataStoreForGlobal(TestNamespace, lhClient, kubeClient, extensionsClient, informerFactories)

	addSetting := func(name types.SettingName, value string) {
		setting := &longhorn.Setting{
			ObjectMeta: metav1.ObjectMeta{Name: string(name), Namespace: TestNamespace},
			Value:      value,
		}
		created, err := lhClient.LonghornV1beta2().Settings(TestNamespace).Create(context.TODO(), setting, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create setting %s: %v", name, err)
		}
		if err := informerFactories.LhInformerFactory.Longhorn().V1beta2().Settings().Informer().GetIndexer().Add(created); err != nil {
			t.Fatalf("index setting %s: %v", name, err)
		}
	}
	addSetting(types.SettingNameSystemManagedComponentsNodeSelector, "")
	addSetting(types.SettingNameTaintToleration, "")
	addSetting(types.SettingNamePriorityClass, "")
	addSetting(types.SettingNameRegistrySecret, "")
	addSetting(types.SettingNameSystemManagedPodsImagePullPolicy, string(types.SystemManagedPodsImagePullPolicyIfNotPresent))
	addSetting(types.SettingNameStorageNetwork, types.CniNetworkNone)
	addSetting(types.SettingNameLogPath, "/var/log/longhorn")
	addSetting(types.SettingNameRecurringSuccessfulJobsHistoryLimit, "1")
	addSetting(types.SettingNameRecurringFailedJobsHistoryLimit, "1")
	addSetting(types.SettingNameAllowEmptyNodeSelectorVolume, "true")
	addSetting(types.SettingNameAllowEmptyDiskSelectorVolume, "true")
	addSetting(types.SettingNameDefaultInstanceManagerImage, TestInstanceManagerImage)
	addSetting(types.SettingNameDefaultEngineImage, TestEngineImage)

	addNode := func(name, osLabel, diskPath, diskUUID string) {
		kn := &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name:   name,
				Labels: map[string]string{corev1.LabelOSStable: osLabel, corev1.LabelHostname: name},
			},
			Status: corev1.NodeStatus{
				NodeInfo: corev1.NodeSystemInfo{OperatingSystem: osLabel},
			},
		}
		createdKN, err := kubeClient.CoreV1().Nodes().Create(context.TODO(), kn, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create k8s node %s: %v", name, err)
		}
		if err := informerFactories.KubeInformerFactory.Core().V1().Nodes().Informer().GetIndexer().Add(createdKN); err != nil {
			t.Fatalf("index k8s node %s: %v", name, err)
		}

		ln := &longhorn.Node{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: TestNamespace},
			Spec: longhorn.NodeSpec{
				AllowScheduling: true,
				Disks: map[string]longhorn.DiskSpec{
					"default-disk": {
						Path:            diskPath,
						Type:            longhorn.DiskTypeFilesystem,
						AllowScheduling: true,
					},
				},
			},
			Status: longhorn.NodeStatus{
				Conditions: []longhorn.Condition{
					{Type: longhorn.NodeConditionTypeReady, Status: longhorn.ConditionStatusTrue},
					{Type: longhorn.NodeConditionTypeSchedulable, Status: longhorn.ConditionStatusTrue},
				},
				DiskStatus: map[string]*longhorn.DiskStatus{
					"default-disk": {
						DiskUUID: diskUUID,
						Type:     longhorn.DiskTypeFilesystem,
						Conditions: []longhorn.Condition{
							{Type: longhorn.DiskConditionTypeReady, Status: longhorn.ConditionStatusTrue},
							{Type: longhorn.DiskConditionTypeSchedulable, Status: longhorn.ConditionStatusTrue},
						},
					},
				},
			},
		}
		createdLN, err := lhClient.LonghornV1beta2().Nodes(TestNamespace).Create(context.TODO(), ln, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create longhorn node %s: %v", name, err)
		}
		if err := informerFactories.LhInformerFactory.Longhorn().V1beta2().Nodes().Informer().GetIndexer().Add(createdLN); err != nil {
			t.Fatalf("index longhorn node %s: %v", name, err)
		}

		im := &longhorn.InstanceManager{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "instance-manager-" + name,
				Namespace: TestNamespace,
				Labels:    types.GetInstanceManagerLabels(name, TestInstanceManagerImage, longhorn.InstanceManagerTypeAllInOne, longhorn.DataEngineTypeV1),
			},
			Spec: longhorn.InstanceManagerSpec{
				Image:      TestInstanceManagerImage,
				NodeID:     name,
				DataEngine: longhorn.DataEngineTypeV1,
			},
			Status: longhorn.InstanceManagerStatus{
				CurrentState: longhorn.InstanceManagerStateRunning,
			},
		}
		createdIM, err := lhClient.LonghornV1beta2().InstanceManagers(TestNamespace).Create(context.TODO(), im, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create im %s: %v", name, err)
		}
		if err := informerFactories.LhInformerFactory.Longhorn().V1beta2().InstanceManagers().Informer().GetIndexer().Add(createdIM); err != nil {
			t.Fatalf("index im %s: %v", name, err)
		}
	}

	addNode("win-a", "windows", `C:\var\lib\longhorn`, "disk-win-a")
	addNode("linux-b", "linux", "/var/lib/longhorn", "disk-linux-b")

	ei := &longhorn.EngineImage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      types.GetEngineImageChecksumName(TestEngineImage),
			Namespace: TestNamespace,
		},
		Spec: longhorn.EngineImageSpec{Image: TestEngineImage},
		Status: longhorn.EngineImageStatus{
			State: longhorn.EngineImageStateDeployed,
			NodeDeploymentMap: map[string]bool{
				"win-a":   true,
				"linux-b": true,
			},
			NodeCapabilities: map[string]longhorn.EngineImageNodeCapabilities{
				"win-a":   types.WindowsV1NodeCapabilities(),
				"linux-b": types.LegacyLinuxNodeCapabilities(),
			},
		},
	}
	createdEI, err := lhClient.LonghornV1beta2().EngineImages(TestNamespace).Create(context.TODO(), ei, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create engine image: %v", err)
	}
	if err := informerFactories.LhInformerFactory.Longhorn().V1beta2().EngineImages().Informer().GetIndexer().Add(createdEI); err != nil {
		t.Fatalf("index engine image: %v", err)
	}

	return ds, kubeClient, lhClient, informerFactories
}

func TestMixedOSLinuxOnlyComponentNodeSelectors(t *testing.T) {
	ds, _, lhClient, informerFactories := newMixedOSTestDataStore(t)

	smCtrl := &ShareManagerController{
		baseController: newBaseController("lh-share-manager", logrus.StandardLogger()),
		serviceAccount: "longhorn-service-account",
	}
	smPod := smCtrl.createPodManifest(
		&longhorn.ShareManager{
			ObjectMeta: metav1.ObjectMeta{Name: "pvc-rwx", Namespace: TestNamespace},
			Spec:       longhorn.ShareManagerSpec{Image: "longhornio/longhorn-share-manager:v1.13.0"},
		},
		longhorn.DataEngineTypeV1, nil, nil, nil, corev1.PullIfNotPresent, nil, "", "", nil, "ext4", nil, nil, "", nil, &nfsServerConfig{},
	)
	if got := smPod.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("ShareManager pod NodeSelector[kubernetes.io/os] = %q, want linux", got)
	}

	rjCtrl := &RecurringJobController{
		baseController: newBaseController("lh-recurring-job", logrus.StandardLogger()),
		namespace:      TestNamespace,
		ds:             ds,
		ManagerImage:   TestManagerImage,
		serviceAccount: "longhorn-service-account",
	}
	cronJob, err := rjCtrl.newCronJob(&longhorn.RecurringJob{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-hourly", Namespace: TestNamespace},
		Spec: longhorn.RecurringJobSpec{
			Name: "snap-hourly",
			Task: longhorn.RecurringJobTypeSnapshot,
			Cron: "0 * * * *",
		},
	})
	if err != nil {
		t.Fatalf("newCronJob: %v", err)
	}
	if got := cronJob.Spec.JobTemplate.Spec.Template.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("RecurringJob CronJob NodeSelector[kubernetes.io/os] = %q, want linux", got)
	}

	sbCtrl := &SupportBundleController{
		baseController: newBaseController("lh-support-bundle", logrus.StandardLogger()),
		namespace:      TestNamespace,
		ds:             ds,
	}
	sbDeploy, err := sbCtrl.newSupportBundleManager(&longhorn.SupportBundle{
		ObjectMeta: metav1.ObjectMeta{Name: "sb-test", Namespace: TestNamespace},
		Status:     longhorn.SupportBundleStatus{Image: "longhornio/support-bundle-kit:v0.0.70"},
	}, nil, corev1.PullIfNotPresent, "", "", 30)
	if err != nil {
		t.Fatalf("newSupportBundleManager: %v", err)
	}
	if got := sbDeploy.Spec.Template.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("SupportBundle Deployment NodeSelector[kubernetes.io/os] = %q, want linux", got)
	}
	foundLinuxCollectorSelector := false
	for _, env := range sbDeploy.Spec.Template.Spec.Containers[0].Env {
		if env.Name == "SUPPORT_BUNDLE_NODE_SELECTOR" && strings.Contains(env.Value, "kubernetes.io/os=linux") {
			foundLinuxCollectorSelector = true
		}
	}
	if !foundLinuxCollectorSelector {
		t.Fatalf("SupportBundle collector SUPPORT_BUNDLE_NODE_SELECTOR missing kubernetes.io/os=linux: %+v", sbDeploy.Spec.Template.Spec.Containers[0].Env)
	}

	bi := &longhorn.BackingImage{
		ObjectMeta: metav1.ObjectMeta{Name: "bi-parrot", Namespace: TestNamespace},
		Spec:       longhorn.BackingImageSpec{DataEngine: longhorn.DataEngineTypeV1},
		Status:     longhorn.BackingImageStatus{UUID: "bi-uuid-1"},
	}
	createdBI, err := lhClient.LonghornV1beta2().BackingImages(TestNamespace).Create(context.TODO(), bi, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create backing image: %v", err)
	}
	if err := informerFactories.LhInformerFactory.Longhorn().V1beta2().BackingImages().Informer().GetIndexer().Add(createdBI); err != nil {
		t.Fatalf("index backing image: %v", err)
	}
	// Unencrypted V1 BackingImages can schedule onto both Linux and Windows nodes.
	winOnlyBI := createdBI.DeepCopy()
	winOnlyBI.Spec.DiskFileSpecMap = map[string]*longhorn.BackingImageDiskFileSpec{
		"disk-linux-b": {DataEngine: longhorn.DataEngineTypeV1},
	}
	winNode, winDisk, err := ds.GetReadyNodeDiskForBackingImage(winOnlyBI, longhorn.DataEngineTypeV1, nil)
	if err != nil {
		t.Fatalf("GetReadyNodeDiskForBackingImage(Windows unencrypted): %v", err)
	}
	if winNode.Name != "win-a" || winDisk != "default-disk" {
		t.Fatalf("GetReadyNodeDiskForBackingImage selected (%s, %s), want (win-a, default-disk)", winNode.Name, winDisk)
	}
	// Encrypted BackingImages must never schedule onto Windows nodes.
	encBI := createdBI.DeepCopy()
	encBI.Name = "bi-enc"
	encBI.Spec.Secret = "luks-secret"
	encBI.Spec.SecretNamespace = TestNamespace
	for i := 0; i < 20; i++ {
		node, _, err := ds.GetReadyNodeDiskForBackingImage(encBI, longhorn.DataEngineTypeV1, nil)
		if err != nil {
			t.Fatalf("GetReadyNodeDiskForBackingImage(encrypted): %v", err)
		}
		if node.Name == "win-a" {
			t.Fatalf("GetReadyNodeDiskForBackingImage selected Windows node %q for encrypted BackingImage", node.Name)
		}
	}
	canWinEnc, err := ds.CanPutBackingImageOnDisk(encBI, "disk-win-a")
	if err != nil {
		t.Fatalf("CanPutBackingImageOnDisk(encrypted, disk-win-a): %v", err)
	}
	if canWinEnc {
		t.Fatal("CanPutBackingImageOnDisk must reject encrypted BackingImage on Windows disk")
	}

	bimCtrl := &BackingImageManagerController{
		baseController: newBaseController("lh-bim", logrus.StandardLogger()),
		namespace:      TestNamespace,
		ds:             ds,
		serviceAccount: "longhorn-service-account",
	}
	bimPod, err := bimCtrl.generateBackingImageManagerPodManifest(&longhorn.BackingImageManager{
		ObjectMeta: metav1.ObjectMeta{Name: "bim-1", Namespace: TestNamespace},
		Spec:       longhorn.BackingImageManagerSpec{NodeID: "linux-b", DiskUUID: "disk-linux-b", DiskPath: "/var/lib/longhorn", Image: "ghcr.io/appmana/backing-image-manager:v1.13.1"},
	}, nil, "", nil, "")
	if err != nil {
		t.Fatalf("generateBackingImageManagerPodManifest: %v", err)
	}
	if got := bimPod.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("BackingImageManager Linux pod NodeSelector[kubernetes.io/os] = %q, want linux", got)
	}

	bidsCtrl := &BackingImageDataSourceController{
		baseController: newBaseController("lh-bids", logrus.StandardLogger()),
		namespace:      TestNamespace,
		ds:             ds,
		bimImageName:   "ghcr.io/appmana/backing-image-manager:v1.13.1",
		serviceAccount: "longhorn-service-account",
	}
	bidsPod, err := bidsCtrl.generateBackingImageDataSourcePodManifest(&longhorn.BackingImageDataSource{
		ObjectMeta: metav1.ObjectMeta{Name: "bi-parrot", Namespace: TestNamespace},
		Spec:       longhorn.BackingImageDataSourceSpec{NodeID: "linux-b", DiskUUID: "disk-linux-b", DiskPath: "/var/lib/longhorn", UUID: "bi-uuid-1", SourceType: longhorn.BackingImageDataSourceTypeDownload},
	})
	if err != nil {
		t.Fatalf("generateBackingImageDataSourcePodManifest: %v", err)
	}
	if got := bidsPod.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("BackingImageDataSource Linux pod NodeSelector[kubernetes.io/os] = %q, want linux", got)
	}

	// Verify Windows HostProcess BIM and BIDS pods + HostProcess Calico safety labels + collision-free ports!
	winBIMPod, err := bimCtrl.generateBackingImageManagerPodManifest(&longhorn.BackingImageManager{
		ObjectMeta: metav1.ObjectMeta{Name: "bim-win-1", Namespace: TestNamespace},
		Spec:       longhorn.BackingImageManagerSpec{NodeID: "win-a", DiskUUID: "disk-win-a", DiskPath: `C:\var\lib\longhorn`, Image: "ghcr.io/appmana/backing-image-manager:v1.13.1"},
	}, nil, "", nil, "")
	if err != nil {
		t.Fatalf("generateBackingImageManagerPodManifest(win-a): %v", err)
	}
	createdWinBIMPod, err := ds.CreatePod(winBIMPod)
	if err != nil {
		t.Fatalf("CreatePod(winBIMPod): %v", err)
	}
	if err := informerFactories.KubeInformerFactory.Core().V1().Pods().Informer().GetIndexer().Add(createdWinBIMPod); err != nil {
		t.Fatalf("index winBIMPod: %v", err)
	}

	winBIDSPod, err := bidsCtrl.generateBackingImageDataSourcePodManifest(&longhorn.BackingImageDataSource{
		ObjectMeta: metav1.ObjectMeta{Name: "bi-parrot", Namespace: TestNamespace},
		Spec:       longhorn.BackingImageDataSourceSpec{NodeID: "win-a", DiskUUID: "disk-win-a", DiskPath: `C:\var\lib\longhorn`, UUID: "bi-uuid-1", SourceType: longhorn.BackingImageDataSourceTypeDownload},
	})
	if err != nil {
		t.Fatalf("generateBackingImageDataSourcePodManifest(win-a): %v", err)
	}
	for name, pod := range map[string]*corev1.Pod{"winBIMPod": winBIMPod, "winBIDSPod": winBIDSPod} {
		if got := pod.Spec.NodeSelector[corev1.LabelOSStable]; got != "windows" {
			t.Fatalf("%s NodeSelector[kubernetes.io/os] = %q, want windows", name, got)
		}
		if !pod.Spec.HostNetwork {
			t.Fatalf("%s must use HostNetwork=true", name)
		}
		if pod.Spec.SecurityContext == nil || pod.Spec.SecurityContext.WindowsOptions == nil || pod.Spec.SecurityContext.WindowsOptions.HostProcess == nil || !*pod.Spec.SecurityContext.WindowsOptions.HostProcess {
			t.Fatalf("%s missing WindowsOptions.HostProcess=true", name)
		}
		if pod.Labels["appmana.io/hostprocess"] != "true" || pod.Labels["appmana-hostprocess"] != "true" {
			t.Fatalf("%s missing HostProcess Calico labels: %+v", name, pod.Labels)
		}
		if len(pod.Spec.Containers[0].Args) == 0 || !strings.Contains(pod.Spec.Containers[0].Args[0], `%CONTAINER_SANDBOX_MOUNT_POINT%\usr\local\bin\backing-image-manager.exe`) {
			t.Fatalf("%s missing sandbox binary path in Args: %+v", name, pod.Spec.Containers[0].Args)
		}
	}
	if winBIMPod.Spec.Containers[0].ReadinessProbe.TCPSocket.Port.IntVal == winBIDSPod.Spec.Containers[0].ReadinessProbe.TCPSocket.Port.IntVal {
		t.Fatalf("concurrent Windows HostProcess BIM and BIDS pods collided on listen port %d", winBIMPod.Spec.Containers[0].ReadinessProbe.TCPSocket.Port.IntVal)
	}

	// Also verify Windows InstanceManager and EngineImage DaemonSet carry HostProcess Calico labels.
	imCtrl := &InstanceManagerController{
		baseController: newBaseController("lh-im", logrus.StandardLogger()),
		namespace:      TestNamespace,
		ds:             ds,
		serviceAccount: "longhorn-service-account",
	}
	winKubeNode, err := ds.GetKubernetesNodeRO("win-a")
	if err != nil {
		t.Fatalf("GetKubernetesNodeRO(win-a): %v", err)
	}
	winIMPod, err := imCtrl.createWindowsInstanceManagerPodSpec(&longhorn.InstanceManager{
		ObjectMeta: metav1.ObjectMeta{Name: "instance-manager-win-a", Namespace: TestNamespace},
		Spec:       longhorn.InstanceManagerSpec{NodeID: "win-a", Image: TestInstanceManagerImage, DataEngine: longhorn.DataEngineTypeV1, Type: longhorn.InstanceManagerTypeAllInOne},
	}, nil, "", nil, winKubeNode, longhorn.DataEngineTypeV1)
	if err != nil {
		t.Fatalf("createWindowsInstanceManagerPodSpec: %v", err)
	}
	if winIMPod.Labels["appmana.io/hostprocess"] != "true" || winIMPod.Labels["appmana-hostprocess"] != "true" {
		t.Fatalf("Windows InstanceManager pod missing HostProcess Calico labels: %+v", winIMPod.Labels)
	}
	eiCtrl := &EngineImageController{
		baseController: newBaseController("lh-ei", logrus.StandardLogger()),
		namespace:      TestNamespace,
		ds:             ds,
		serviceAccount: "longhorn-service-account",
	}
	winEIDS := eiCtrl.createWindowsEngineImageDaemonSetSpec(&longhorn.EngineImage{
		ObjectMeta: metav1.ObjectMeta{Name: "ei-test", Namespace: TestNamespace},
		Spec:       longhorn.EngineImageSpec{Image: TestEngineImage},
	}, "engine-image-ei-test-windows", nil, "", "", corev1.PullIfNotPresent, nil)
	if winEIDS.Spec.Template.Labels["appmana.io/hostprocess"] != "true" || winEIDS.Spec.Template.Labels["appmana-hostprocess"] != "true" {
		t.Fatalf("Windows EngineImage DaemonSet pod template missing HostProcess Calico labels: %+v", winEIDS.Spec.Template.Labels)
	}

	sr := &longhorn.SystemRestore{ObjectMeta: metav1.ObjectMeta{Name: "sr-1", Namespace: TestNamespace}}
	winSR := &SystemRestoreController{ds: ds, controllerID: "win-a"}
	linuxSR := &SystemRestoreController{ds: ds, controllerID: "linux-b"}
	if winSR.isResponsibleFor(sr) {
		t.Fatal("Windows manager must not claim SystemRestore ownership")
	}
	if !linuxSR.isResponsibleFor(sr) {
		t.Fatal("Linux manager must be eligible for SystemRestore ownership")
	}
}

func TestMixedOSVolumeCapabilitySelectionAndHeadlessAttach(t *testing.T) {
	ds, _, _, _ := newMixedOSTestDataStore(t)

	encryptedVol := &longhorn.Volume{
		ObjectMeta: metav1.ObjectMeta{Name: "vol-enc", Namespace: TestNamespace},
		Spec: longhorn.VolumeSpec{
			DataEngine:         longhorn.DataEngineTypeV1,
			Image:              TestEngineImage,
			AccessMode:         longhorn.AccessModeReadWriteOnce,
			Encrypted:          true,
			Frontend:           longhorn.VolumeFrontendBlockDev,
			WorkloadFileSystem: "ext4",
		},
		Status: longhorn.VolumeStatus{CurrentImage: TestEngineImage},
	}

	nodes, err := listNodesAbleToRunVolume(ds, encryptedVol)
	if err != nil {
		t.Fatalf("listNodesAbleToRunVolume: %v", err)
	}
	if _, exists := nodes["win-a"]; exists {
		t.Fatal("Windows node must not be listed as able to run encrypted volume controller")
	}
	if _, exists := nodes["linux-b"]; !exists {
		t.Fatal("Linux node must be listed as able to run encrypted volume controller")
	}

	winVolCtrl := &VolumeController{ds: ds, controllerID: "win-a"}
	linuxVolCtrl := &VolumeController{ds: ds, controllerID: "linux-b"}
	winResp, err := winVolCtrl.isResponsibleFor(encryptedVol, TestEngineImage)
	if err != nil {
		t.Fatalf("win isResponsibleFor: %v", err)
	}
	if winResp {
		t.Fatal("Windows manager must not claim ownership of detached encrypted volume")
	}
	linuxResp, err := linuxVolCtrl.isResponsibleFor(encryptedVol, TestEngineImage)
	if err != nil {
		t.Fatalf("linux isResponsibleFor: %v", err)
	}
	if !linuxResp {
		t.Fatal("Linux manager must claim ownership of detached encrypted volume")
	}

	ext4Vol := &longhorn.Volume{
		ObjectMeta: metav1.ObjectMeta{Name: "vol-ext4", Namespace: TestNamespace},
		Spec: longhorn.VolumeSpec{
			DataEngine:         longhorn.DataEngineTypeV1,
			Image:              TestEngineImage,
			AccessMode:         longhorn.AccessModeReadWriteOnce,
			Frontend:           longhorn.VolumeFrontendBlockDev,
			WorkloadFileSystem: "ext4",
		},
		Status: longhorn.VolumeStatus{CurrentImage: TestEngineImage, OwnerID: "win-a"},
	}
	expandNode, err := pickFrontendCapableAttachmentNodeID(ds, ext4Vol, "win-a")
	if err != nil {
		t.Fatalf("pickFrontendCapableAttachmentNodeID: %v", err)
	}
	if expandNode != "linux-b" {
		t.Fatalf("pickFrontendCapableAttachmentNodeID(ext4, preferred=win-a) = %q, want linux-b", expandNode)
	}

	ntfsMaintenanceVol := &longhorn.Volume{
		ObjectMeta: metav1.ObjectMeta{Name: "vol-ntfs", Namespace: TestNamespace},
		Spec: longhorn.VolumeSpec{
			DataEngine:         longhorn.DataEngineTypeV1,
			Image:              TestEngineImage,
			AccessMode:         longhorn.AccessModeReadWriteOnce,
			Frontend:           longhorn.VolumeFrontendBlockDev,
			WorkloadFileSystem: "ntfs",
			NodeID:             "linux-b",
			DisableFrontend:    true,
		},
		Status: longhorn.VolumeStatus{
			CurrentImage:     TestEngineImage,
			FrontendDisabled: true,
		},
	}
	if err := linuxVolCtrl.validateVolumeRuntimeCapabilities(ntfsMaintenanceVol, nil, nil); err != nil {
		t.Fatalf("headless maintenance attachment of NTFS volume on Linux node should succeed, got: %v", err)
	}
}
