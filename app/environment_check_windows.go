package app

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/longhorn/longhorn-manager/types"
)

const (
	envWindowsFirewallRemoteAddresses = "LONGHORN_WINDOWS_FIREWALL_REMOTE_ADDRESSES"
	windowsFirewallRuleName           = "LonghornWindowsV1Inbound"
)

func platformEnvironmentCheck() error {
	// Windows client editions are intentionally excluded. Server editions ship
	// the supported iSCSI initiator service used by the Windows V1 frontend.
	command := `$productType=(Get-CimInstance Win32_OperatingSystem).ProductType; ` +
		`$service=Get-Service MSiSCSI -ErrorAction Stop; ` +
		`if (($productType -notin 2,3) -or ($service.Status -ne 'Running')) { exit 1 }`
	output, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command).CombinedOutput()
	if err != nil {
		return fmt.Errorf("Windows Server MSiSCSI environment check failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if err := ensureWindowsFirewallRules(os.Getenv(envWindowsFirewallRemoteAddresses)); err != nil {
		return err
	}
	return configureWindowsKubernetesServiceEndpoint()
}

func platformAPIServerAddresses(currentIP string) []string {
	primary := types.GetAPIServerAddressFromIP(currentIP)
	trimmed := strings.TrimSpace(currentIP)
	if trimmed == "" || trimmed == "0.0.0.0" || trimmed == "::" {
		return []string{primary}
	}
	loopback := types.GetAPIServerAddressFromIP("127.0.0.1")
	if primary == loopback {
		return []string{primary}
	}
	return []string{primary, loopback}
}

func parseWindowsFirewallRemoteAddresses(raw string) (enabled bool, remove bool, remotes []string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false, false, nil, nil
	}
	switch strings.ToLower(trimmed) {
	case "false", "off", "none", "disabled":
		return false, true, nil, nil
	}
	seen := map[string]struct{}{}
	for _, token := range strings.Split(trimmed, ",") {
		candidate := strings.TrimSpace(token)
		if candidate == "" {
			continue
		}
		normalized := candidate
		if strings.EqualFold(candidate, "localsubnet") {
			normalized = "LocalSubnet"
		} else if ip := net.ParseIP(candidate); ip != nil {
			normalized = ip.String()
		} else if _, cidr, parseErr := net.ParseCIDR(candidate); parseErr == nil {
			normalized = cidr.String()
		} else {
			return false, false, nil, fmt.Errorf("invalid %s entry %q: must be LocalSubnet, IP, or CIDR", envWindowsFirewallRemoteAddresses, candidate)
		}
		key := strings.ToLower(normalized)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		remotes = append(remotes, normalized)
	}
	if len(remotes) == 0 {
		return false, false, nil, nil
	}
	return true, false, remotes, nil
}

func buildWindowsFirewallScript(enabled, remove bool, remotes []string) string {
	if remove {
		return fmt.Sprintf(
			`$ErrorActionPreference='Stop'; `+
				`$existing=Get-NetFirewallRule -Name '%s' -ErrorAction SilentlyContinue; `+
				`if ($null -ne $existing) { $existing | Remove-NetFirewallRule -ErrorAction Stop | Out-Null }; `+
				`exit 0`,
			windowsFirewallRuleName,
		)
	}
	if !enabled || len(remotes) == 0 {
		return ""
	}
	quotedRemotes := make([]string, 0, len(remotes))
	for _, r := range remotes {
		quotedRemotes = append(quotedRemotes, "'"+r+"'")
	}
	ports := `'3260','8000-8099','8500-8501','9500-9503','10000-20000','30000-31000'`
	remoteArray := "@(" + strings.Join(quotedRemotes, ",") + ")"
	return fmt.Sprintf(
		`$ErrorActionPreference='Stop'; `+
			`$ruleName='%s'; `+
			`$ports=@(%s); `+
			`$remotes=%s; `+
			`$existing=Get-NetFirewallRule -Name $ruleName -ErrorAction SilentlyContinue; `+
			`if ($null -eq $existing) { `+
			`  New-NetFirewallRule -Name $ruleName -DisplayName 'Longhorn Windows V1 Inbound' -Direction Inbound -Action Allow -Enabled True -Profile Any -Protocol TCP -LocalPort $ports -RemoteAddress $remotes | Out-Null `+
			`} else { `+
			`  Set-NetFirewallRule -Name $ruleName -Direction Inbound -Action Allow -Enabled True -Profile Any -Protocol TCP -LocalPort $ports -RemoteAddress $remotes | Out-Null `+
			`}; `+
			`exit 0`,
		windowsFirewallRuleName,
		ports,
		remoteArray,
	)
}

func ensureWindowsFirewallRules(raw string) error {
	enabled, remove, remotes, err := parseWindowsFirewallRemoteAddresses(raw)
	if err != nil {
		return err
	}
	script := buildWindowsFirewallScript(enabled, remove, remotes)
	if script == "" {
		return nil
	}
	output, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("Windows Firewall reconciliation (%s) failed: %w: %s", windowsFirewallRuleName, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func platformStartsWebhooks() bool {
	// The Linux control-plane managers own the admission and conversion
	// webhooks. Windows managers run node-local controllers and data services.
	return false
}

func configureWindowsKubernetesServiceEndpoint() error {
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	port := os.Getenv("KUBERNETES_SERVICE_PORT")
	if port == "" {
		port = "443"
	}
	if host != "" {
		connection, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 2*time.Second)
		if err == nil {
			_ = connection.Close()
			return nil
		}
	}

	// Some Windows kube-proxy/HNS combinations create Service policies that
	// are unreachable from HostProcess containers. Kubelet already has a local
	// API proxy endpoint; reuse only its address while retaining this pod's
	// service-account token and CA through rest.InClusterConfig.
	paths := discoverWindowsKubeletKubeconfigPaths()
	for _, path := range paths {
		endpoint, err := kubeconfigServerEndpoint(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.Setenv("KUBERNETES_SERVICE_HOST", endpoint.Hostname()); err != nil {
			return err
		}
		endpointPort := endpoint.Port()
		if endpointPort == "" {
			endpointPort = "443"
		}
		return os.Setenv("KUBERNETES_SERVICE_PORT", endpointPort)
	}
	return fmt.Errorf("Kubernetes Service VIP %s is unreachable and no kubelet kubeconfig was found", net.JoinHostPort(host, port))
}

func discoverWindowsKubeletKubeconfigPaths() []string {
	paths := []string{}
	if configured := strings.TrimSpace(os.Getenv("KUBELET_KUBECONFIG")); configured != "" {
		paths = append(paths, configured)
	}

	// Kubelet owns the path, so read the running process instead of assuming a
	// Kubernetes distribution or install root. PowerShell performs the Windows
	// command-line parsing and returns only the configured path.
	command := `$process=Get-CimInstance Win32_Process -Filter "Name='kubelet.exe'" | Select-Object -First 1; ` +
		`if ($null -ne $process) { ` +
		`$match=[regex]::Match($process.CommandLine, '(?i)(?:^|\s)--kubeconfig(?:=|\s+)(?:"([^"]+)"|([^\s]+))'); ` +
		`if ($match.Success) { if ($match.Groups[1].Success) { $match.Groups[1].Value } else { $match.Groups[2].Value } } }`
	if output, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command).Output(); err == nil {
		if discovered := strings.TrimSpace(string(output)); discovered != "" {
			paths = append(paths, discovered)
		}
	}

	// These are compatibility fallbacks for kubelets whose process command line
	// cannot be queried. Forward slashes avoid YAML and PowerShell escaping.
	paths = append(paths,
		`C:/var/lib/kubelet/kubeconfig`,
		`C:/var/lib/k0s/kubelet.conf`,
		`C:/etc/kubernetes/kubelet.conf`,
		`C:/var/lib/rancher/rke2/agent/kubelet.kubeconfig`,
	)
	seen := map[string]struct{}{}
	unique := make([]string, 0, len(paths))
	for _, path := range paths {
		key := strings.ToLower(filepath.Clean(path))
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, path)
	}
	return unique
}

func kubeconfigServerEndpoint(path string) (*url.URL, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "server:") {
			continue
		}
		endpoint, err := url.Parse(strings.TrimSpace(strings.TrimPrefix(line, "server:")))
		if err != nil || endpoint.Hostname() == "" {
			return nil, fmt.Errorf("invalid Kubernetes server endpoint in %s", path)
		}
		return endpoint, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("Kubernetes server endpoint is absent from %s", path)
}
