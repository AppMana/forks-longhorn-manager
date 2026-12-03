package app

import (
	"context"
	"fmt"

	"github.com/urfave/cli/v3"
)

// The Windows CSI node service is a separate HostProcess binary. The manager
// image intentionally retains command names so scripts fail clearly instead of
// silently invoking the Linux implementation.
func DeployDriverCmd() *cli.Command {
	return unsupportedWindowsCommand("deploy-driver")
}

func CSICommand() *cli.Command {
	return unsupportedWindowsCommand("csi")
}

func unsupportedWindowsCommand(name string) *cli.Command {
	return &cli.Command{
		Name:   name,
		Hidden: true,
		Action: func(context.Context, *cli.Command) error {
			return fmt.Errorf("%s is provided by the longhorn-windows-csi HostProcess service", name)
		},
	}
}
