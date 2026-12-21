package service

import (
	"os"
	"path/filepath"
	"strings"
)

// WindowsTaskNameForBinary keeps MCG and legacy MGY service registrations separate.
func WindowsTaskNameForBinary(binaryPath string) string {
	name := filepath.Base(strings.ReplaceAll(strings.TrimSpace(binaryPath), `\`, "/"))
	if strings.EqualFold(name, "mcg.exe") {
		return "MCGGateway"
	}
	return DefaultWindowsTaskName
}

// CurrentWindowsTaskName returns the task used by the running gateway executable.
func CurrentWindowsTaskName() string {
	binaryPath, _ := os.Executable()
	return WindowsTaskNameForBinary(binaryPath)
}
