//go:build !windows

package proxy

import "fmt"

func desktopEngineLaunchSupported(string, string) bool { return false }

func launchDesktopEngine(engine string) error {
	return fmt.Errorf("launching %s desktop applications is supported only on Windows", engine)
}
