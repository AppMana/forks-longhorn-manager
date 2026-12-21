package controller

import (
	"fmt"
	"hash/fnv"
	"net"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/longhorn/longhorn-manager/datastore"
	"github.com/longhorn/longhorn-manager/types"
)

const (
	windowsBackingImageBasePort  = 30000
	windowsBackingImageSlotWidth = 16
	windowsBackingImageSlotCount = 62
)

type windowsBackingImagePortSlot struct {
	listenPort int
	syncPort   int
	exportPort int
	portRange  string
}

func allocateWindowsBackingImagePortSlot(ds *datastore.DataStore, namespace, nodeID, podName string) (windowsBackingImagePortSlot, error) {
	occupied := map[int]bool{}
	annotKey := types.GetLonghornLabelKey(types.WindowsBackingImageListenPortAnnotationKeySuffix)
	if ds != nil {
		if pods, err := ds.ListPodsRO(namespace); err == nil {
			for _, p := range pods {
				if p == nil || p.DeletionTimestamp != nil || p.Name == podName || p.Spec.NodeName != nodeID {
					continue
				}
				if p.Annotations == nil {
					continue
				}
				if portStr := p.Annotations[annotKey]; portStr != "" {
					if port, convErr := strconv.Atoi(portStr); convErr == nil && port >= windowsBackingImageBasePort {
						slot := (port - windowsBackingImageBasePort) / windowsBackingImageSlotWidth
						if slot >= 0 && slot < windowsBackingImageSlotCount {
							occupied[slot] = true
						}
					}
				}
			}
		}
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(podName))
	startSlot := int(h.Sum32() % windowsBackingImageSlotCount)
	chosen := -1
	for i := 0; i < windowsBackingImageSlotCount; i++ {
		candidate := (startSlot + i) % windowsBackingImageSlotCount
		if !occupied[candidate] {
			chosen = candidate
			break
		}
	}
	if chosen < 0 {
		return windowsBackingImagePortSlot{}, fmt.Errorf("no free Windows backing-image HostProcess port slots on node %s", nodeID)
	}

	base := windowsBackingImageBasePort + chosen*windowsBackingImageSlotWidth
	return windowsBackingImagePortSlot{
		listenPort: base,
		syncPort:   base + 1,
		exportPort: base + 2,
		portRange:  fmt.Sprintf("%d-%d", base+3, base+windowsBackingImageSlotWidth-1),
	}, nil
}

func podControlEndpoint(pod *corev1.Pod, ip string) string {
	if ip == "" || pod == nil || pod.Annotations == nil {
		return ip
	}
	if portStr := pod.Annotations[types.GetLonghornLabelKey(types.WindowsBackingImageListenPortAnnotationKeySuffix)]; portStr != "" {
		return net.JoinHostPort(ip, portStr)
	}
	return ip
}

// escapeWindowsCmdMeta escapes cmd.exe metacharacters on unspaced tokens passed
// through `cmd.exe /S /C` (tokens containing spaces are already quoted by Go's
// Windows command-line builder).
func escapeWindowsCmdMeta(arg string) string {
	if strings.ContainsAny(arg, " \t\"") || !strings.ContainsAny(arg, "&|<>^") {
		return arg
	}
	var b strings.Builder
	b.Grow(len(arg) + 4)
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '&', '|', '<', '>', '^':
			b.WriteByte('^')
		}
		b.WriteByte(arg[i])
	}
	return b.String()
}
