//go:build !windows

package proxy

import (
	"context"
	"fmt"
)

func verifyOpenCodeDesktopInstaller(context.Context, string) error {
	return fmt.Errorf("OpenCode 一键更新目前只支持 Windows 桌面端")
}

func launchOpenCodeDesktopInstaller(string) error {
	return fmt.Errorf("OpenCode 一键更新目前只支持 Windows 桌面端")
}
