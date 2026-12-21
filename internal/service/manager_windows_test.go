//go:build windows

package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsManagerIdentity(t *testing.T) {
	mgr, err := NewManager()
	if err != nil {
		t.Fatal(err)
	}
	m := mgr.(*windowsManager)
	if m.ServiceName() != CurrentWindowsTaskName() || m.ConfigPath() != `\`+CurrentWindowsTaskName() {
		t.Fatalf("inconsistent task identity: %#v", m)
	}
	if m.binaryPath == "" {
		t.Fatal("missing executable path")
	}
}

func TestFindGatewayPIDsNative(t *testing.T) {
	binaryPath, err := ResolveBinaryPath("")
	if err != nil {
		t.Fatal(err)
	}
	imagePath, err := windowsProcessImagePath(os.Getpid())
	if err != nil || !strings.EqualFold(filepath.Clean(imagePath), filepath.Clean(binaryPath)) {
		t.Fatalf("process image = %q, err = %v, want %q", imagePath, err, binaryPath)
	}
	for _, tt := range []struct {
		name     string
		selfPID  int
		binary   string
		wantSelf bool
	}{
		{"matching path", 0, binaryPath, true},
		{"case insensitive", 0, strings.ToUpper(binaryPath), true},
		{"exclude caller", os.Getpid(), binaryPath, false},
		{"same name different directory", 0, filepath.Join(t.TempDir(), filepath.Base(binaryPath)), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pids, err := findGatewayPIDsNative(tt.selfPID, tt.binary)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, pid := range pids {
				found = found || pid == os.Getpid()
			}
			if found != tt.wantSelf {
				t.Fatalf("found current PID = %v, want %v (pids %v)", found, tt.wantSelf, pids)
			}
		})
	}
	if pids := (&windowsManager{}).findGatewayPIDs(context.Background()); len(pids) != 0 {
		t.Fatalf("empty executable path matched processes: %v", pids)
	}
}
