//go:build !windows

package codexbridge

import "fmt"

func Run() error {
	return fmt.Errorf("Codex Desktop bridge mode is supported only on Windows")
}
