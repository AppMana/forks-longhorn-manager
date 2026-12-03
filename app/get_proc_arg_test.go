package app

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestBuildDetectionPodSpecPinsLinuxOS(t *testing.T) {
	pod := buildDetectionPodSpec(KubeletDetectionPodName, "longhorn-service-account", "longhornio/longhorn-manager:v1.13.0", GetKubeletCmdlineScript, nil, "", "", nil)
	if got := pod.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("expected detection pod %s=%q, got %q", corev1.LabelOSStable, "linux", got)
	}

	callerSelector := map[string]string{"storage": "true"}
	podWithCustom := buildDetectionPodSpec(KubeletDetectionPodName, "longhorn-service-account", "longhornio/longhorn-manager:v1.13.0", GetKubeletCmdlineScript, nil, "", "", callerSelector)
	if got := podWithCustom.Spec.NodeSelector[corev1.LabelOSStable]; got != "linux" {
		t.Fatalf("expected detection pod %s=%q, got %q", corev1.LabelOSStable, "linux", got)
	}
	if got := podWithCustom.Spec.NodeSelector["storage"]; got != "true" {
		t.Fatalf("expected detection pod storage=true, got %q", got)
	}
	if _, mutated := callerSelector[corev1.LabelOSStable]; mutated {
		t.Fatal("buildDetectionPodSpec mutated caller nodeSelector map")
	}
}
