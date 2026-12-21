package app

import (
	"strings"
	"testing"
)

func TestDiscoverWindowsKubeletKubeconfigPathsPrefersOverride(t *testing.T) {
	const configured = `D:/kubelet/state/kubelet.conf`
	t.Setenv("KUBELET_KUBECONFIG", configured)

	paths := discoverWindowsKubeletKubeconfigPaths()
	if len(paths) == 0 || paths[0] != configured {
		t.Fatalf("paths = %v, want explicit override first", paths)
	}
	seen := map[string]struct{}{}
	for _, path := range paths {
		key := strings.ToLower(path)
		if _, exists := seen[key]; exists {
			t.Fatalf("duplicate path %q in %v", path, paths)
		}
		seen[key] = struct{}{}
	}
}

func TestParseWindowsFirewallRemoteAddresses(t *testing.T) {
	enabled, remove, remotes, err := parseWindowsFirewallRemoteAddresses("localsubnet, 192.0.2.0/24, 10.244.0.0/16, LocalSubnet")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !enabled || remove || len(remotes) != 3 || remotes[0] != "LocalSubnet" || remotes[1] != "192.0.2.0/24" || remotes[2] != "10.244.0.0/16" {
		t.Fatalf("got enabled=%v remove=%v remotes=%v", enabled, remove, remotes)
	}
	script := buildWindowsFirewallScript(enabled, remove, remotes)
	for _, needle := range []string{"LonghornWindowsV1Inbound", "3260", "8000-8099", "8500-8501", "9500-9503", "10000-20000", "30000-31000", "'LocalSubnet','192.0.2.0/24','10.244.0.0/16'"} {
		if !strings.Contains(script, needle) {
			t.Fatalf("script %q missing %q", script, needle)
		}
	}

	enabled, remove, remotes, err = parseWindowsFirewallRemoteAddresses("disabled")
	if err != nil || enabled || !remove || len(remotes) != 0 {
		t.Fatalf("expected disabled to trigger removal: enabled=%v remove=%v remotes=%v err=%v", enabled, remove, remotes, err)
	}
	removeScript := buildWindowsFirewallScript(enabled, remove, remotes)
	if !strings.Contains(removeScript, "Get-NetFirewallRule") || !strings.HasSuffix(removeScript, "exit 0") {
		t.Fatalf("expected idempotent remove script ending in exit 0, got %q", removeScript)
	}
	if _, _, _, err := parseWindowsFirewallRemoteAddresses("192.0.2.0/24; Remove-Item C:/"); err == nil {
		t.Fatal("expected invalid firewall address input to be rejected")
	}
}

func TestPlatformAPIServerAddressesIncludesLoopbackOnWindows(t *testing.T) {
	got := platformAPIServerAddresses("192.0.2.20")
	if len(got) != 2 || got[0] != "192.0.2.20:9500" || got[1] != "127.0.0.1:9500" {
		t.Fatalf("platformAPIServerAddresses(192.0.2.20) = %v, want [192.0.2.20:9500 127.0.0.1:9500]", got)
	}
	if single := platformAPIServerAddresses("127.0.0.1"); len(single) != 1 || single[0] != "127.0.0.1:9500" {
		t.Fatalf("platformAPIServerAddresses(127.0.0.1) = %v, want [127.0.0.1:9500]", single)
	}
	if wildcard := platformAPIServerAddresses("0.0.0.0"); len(wildcard) != 1 || wildcard[0] != "0.0.0.0:9500" {
		t.Fatalf("platformAPIServerAddresses(0.0.0.0) = %v, want [0.0.0.0:9500]", wildcard)
	}
}
