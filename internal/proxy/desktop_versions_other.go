//go:build !windows

package proxy

import "context"

func readInstalledDesktopVersions(context.Context) map[string]string {
	return nil
}
